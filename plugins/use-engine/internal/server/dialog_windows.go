//go:build windows

package server

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf16"
)

// 同一时刻只允许一个系统选择窗口，否则连点两下会弹出两个框，用户分不清。
var dialogMu sync.Mutex

// pickFolder 用系统自带的文件夹选择器（IFileOpenDialog + FOS_PICKFOLDERS），
// 选完把绝对路径原样返回。页面本身拿不到绝对路径，只能由本机进程代劳。
func pickFolder(title, initial string) (string, error) {
	if !dialogMu.TryLock() {
		return "", errDialogBusy
	}
	defer dialogMu.Unlock()

	outFile := filepath.Join(os.TempDir(), fmt.Sprintf("use-folder-%d.txt", time.Now().UnixNano()))
	defer os.Remove(outFile)

	// 这一层 context 让"程序退出"能立刻收掉还开着的选择器，不必等超时。
	runCtx, stopRun := context.WithCancel(context.Background())
	defer stopRun()
	dialogCtxMu.Lock()
	dialogCancel = stopRun
	dialogCtxMu.Unlock()
	defer func() {
		dialogCtxMu.Lock()
		dialogCancel = nil
		dialogCtxMu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(runCtx, 3*time.Minute)
	defer cancel()

	// 脚本用 -EncodedCommand 传（UTF-16LE + base64），免得命令行里的引号和中文被转义搞坏。
	cmd := exec.CommandContext(ctx, "powershell.exe",
		"-NoProfile", "-NonInteractive", "-STA", "-ExecutionPolicy", "Bypass",
		"-EncodedCommand", encodePS(folderScript))
	cmd.Env = append(os.Environ(),
		"USE_TITLE="+title,
		"USE_INITIAL="+initial,
		"USE_OUT="+outFile,
		fmt.Sprintf("USE_PARENT=%d", os.Getpid()))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", errors.New("等待选择超时，已自动关闭")
		}
		msg := strings.TrimSpace(stderr.String())
		if msg != "" {
			return "", fmt.Errorf("%v（%s）", err, msg)
		}
		return "", err
	}

	b, err := os.ReadFile(outFile)
	if err != nil {
		return "", errors.New("选择器没有返回结果")
	}
	return strings.TrimSpace(strings.TrimPrefix(string(b), "\ufeff")), nil
}

// encodePS 把脚本转成 powershell.exe -EncodedCommand 需要的格式。
func encodePS(s string) string {
	u := utf16.Encode([]rune(s))
	b := make([]byte, len(u)*2)
	for i, v := range u {
		b[i*2] = byte(v)
		b[i*2+1] = byte(v >> 8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

const folderScript = `$ErrorActionPreference = 'Stop'

$src = @'
using System;
using System.Text;
using System.Threading;
using System.Runtime.InteropServices;

public static class FolderPicker
{
    [StructLayout(LayoutKind.Sequential)]
    private struct RECT { public int Left, Top, Right, Bottom; }

    private delegate bool EnumProc(IntPtr h, IntPtr l);

    [DllImport("user32.dll")] private static extern bool EnumWindows(EnumProc cb, IntPtr l);
    [DllImport("user32.dll")] private static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)] private static extern int GetClassName(IntPtr h, StringBuilder s, int n);
    [DllImport("user32.dll")] private static extern bool SetWindowPos(IntPtr h, IntPtr after, int x, int y, int cx, int cy, uint flags);
    [DllImport("user32.dll")] private static extern bool SetForegroundWindow(IntPtr h);
    [DllImport("user32.dll")] private static extern IntPtr GetForegroundWindow();
    [DllImport("user32.dll")] private static extern bool GetWindowRect(IntPtr h, out RECT r);
    [DllImport("user32.dll")] private static extern int GetSystemMetrics(int i);
    [DllImport("kernel32.dll")] private static extern uint GetCurrentProcessId();

    [ComImport, Guid("DC1C5A9C-E88A-4dde-A5A1-60F82A20AEF7")]
    private class FileOpenDialogRcw { }

    [ComImport, Guid("42f85136-db7e-439c-85f1-e4075d135fc8"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    private interface IFileDialog
    {
        [PreserveSig] int Show(IntPtr parent);
        void SetFileTypes(uint c, IntPtr spec);
        void SetFileTypeIndex(uint i);
        void GetFileTypeIndex(out uint i);
        void Advise(IntPtr pfde, out uint cookie);
        void Unadvise(uint cookie);
        void SetOptions(uint fos);
        void GetOptions(out uint fos);
        void SetDefaultFolder(IShellItem psi);
        void SetFolder(IShellItem psi);
        void GetFolder(out IShellItem ppsi);
        void GetCurrentSelection(out IShellItem ppsi);
        void SetFileName([MarshalAs(UnmanagedType.LPWStr)] string name);
        void GetFileName([MarshalAs(UnmanagedType.LPWStr)] out string name);
        void SetTitle([MarshalAs(UnmanagedType.LPWStr)] string title);
        void SetOkButtonLabel([MarshalAs(UnmanagedType.LPWStr)] string text);
        void SetFileNameLabel([MarshalAs(UnmanagedType.LPWStr)] string label);
        void GetResult(out IShellItem ppsi);
        void AddPlace(IShellItem psi, int fdap);
        void SetDefaultExtension([MarshalAs(UnmanagedType.LPWStr)] string ext);
        void Close(int hr);
        void SetClientGuid(ref Guid guid);
        void ClearClientData();
        void SetFilter(IntPtr filter);
    }

    [ComImport, Guid("43826d1e-e718-42ee-bc55-a1e261c37bfe"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    private interface IShellItem
    {
        void BindToHandler(IntPtr pbc, ref Guid bhid, ref Guid riid, out IntPtr ppv);
        void GetParent(out IShellItem ppsi);
        void GetDisplayName(uint sigdn, [MarshalAs(UnmanagedType.LPWStr)] out string name);
        void GetAttributes(uint mask, out uint attrs);
        void Compare(IShellItem psi, uint hint, out int order);
    }

    [DllImport("shell32.dll", CharSet = CharSet.Unicode, PreserveSig = false)]
    private static extern IShellItem SHCreateItemFromParsingName(
        [MarshalAs(UnmanagedType.LPWStr)] string path,
        IntPtr pbc,
        [MarshalAs(UnmanagedType.LPStruct)] Guid riid);

    [DllImport("kernel32.dll", SetLastError = true)]
    private static extern IntPtr OpenProcess(uint access, bool inherit, uint pid);

    [DllImport("kernel32.dll")]
    private static extern uint WaitForSingleObject(IntPtr handle, uint ms);

    [DllImport("kernel32.dll")]
    private static extern bool CloseHandle(IntPtr handle);

    private static Timer guard;
    private static Timer watch;
    private static IntPtr parentHandle = IntPtr.Zero;
    private static int ticks;
    private static bool placed;

    public static string Pick(string title, string initial)
    {
        const uint FOS_PICKFOLDERS = 0x20;
        const uint FOS_FORCEFILESYSTEM = 0x40;
        const uint FOS_PATHMUSTEXIST = 0x800;
        const uint SIGDN_FILESYSPATH = 0x80058000;
        Guid iid = new Guid("43826d1e-e718-42ee-bc55-a1e261c37bfe");

        var dlg = (IFileDialog)new FileOpenDialogRcw();
        uint opts;
        dlg.GetOptions(out opts);
        dlg.SetOptions(opts | FOS_PICKFOLDERS | FOS_FORCEFILESYSTEM | FOS_PATHMUSTEXIST);
        if (!string.IsNullOrEmpty(title)) dlg.SetTitle(title);
        if (!string.IsNullOrEmpty(initial)) {
            try { dlg.SetFolder(SHCreateItemFromParsingName(initial, IntPtr.Zero, iid)); }
            catch { }
        }

        StartGuard();
        StartWatch();
        int hr;
        try { hr = dlg.Show(GetForegroundWindow()); }
        finally { StopGuard(); StopWatch(); }
        if (hr != 0) return "";

        IShellItem item;
        dlg.GetResult(out item);
        string path;
        item.GetDisplayName(SIGDN_FILESYSPATH, out path);
        return path == null ? "" : path;
    }

    // 系统选择框偶尔会跑到屏幕外或被别的窗口盖住，这里在新窗口出现后的几秒里
    // 反复把它拉回可见区域并置前，避免用户"点了但什么都没看到"。
    private static void StartGuard()
    {
        ticks = 0;
        placed = false;
        guard = new Timer(_ =>
        {
            try
            {
                if (Interlocked.Increment(ref ticks) > 20) { StopGuard(); return; }
                BringToFront();
            }
            catch { }
        }, null, 120, 150);
    }

    private static void StopGuard()
    {
        Timer g = guard;
        guard = null;
        if (g != null) g.Dispose();
    }

    // 主程序被强制结束时（任务管理器结束、崩溃），这个选择窗口本来是"孤儿"，
    // 会一直挂在屏幕上，用户再点一次又会觉得程序卡住。这里盯着父进程句柄，
    // 一旦它消失就自行退出，窗口随之关闭，不留残影。
    private static bool ParentGone()
    {
        if (parentHandle == IntPtr.Zero)
        {
            int pid;
            if (!int.TryParse(Environment.GetEnvironmentVariable("USE_PARENT"), out pid) || pid <= 0) return false;
            parentHandle = OpenProcess(0x00100000, false, (uint)pid); // SYNCHRONIZE
            if (parentHandle == IntPtr.Zero) return true;
        }
        return WaitForSingleObject(parentHandle, 0) == 0;
    }

    private static void StartWatch()
    {
        watch = new Timer(_ =>
        {
            try { if (ParentGone()) Environment.Exit(0); }
            catch { }
        }, null, 250, 250);
    }

    private static void StopWatch()
    {
        Timer w = watch;
        watch = null;
        if (w != null) w.Dispose();
        if (parentHandle != IntPtr.Zero)
        {
            try { CloseHandle(parentHandle); } catch { }
            parentHandle = IntPtr.Zero;
        }
    }

    private static void BringToFront()
    {
        uint me = GetCurrentProcessId();
        IntPtr found = IntPtr.Zero;
        EnumWindows((h, l) =>
        {
            uint pid;
            GetWindowThreadProcessId(h, out pid);
            if (pid != me) return true;
            var sb = new StringBuilder(64);
            GetClassName(h, sb, 64);
            if (sb.ToString() == "#32770") { found = h; return false; }
            return true;
        }, IntPtr.Zero);
        if (found == IntPtr.Zero) return;

        RECT r;
        GetWindowRect(found, out r);
        int vx = GetSystemMetrics(76), vy = GetSystemMetrics(77);
        int vw = GetSystemMetrics(78), vh = GetSystemMetrics(79);
        bool outside = r.Right < vx || r.Left > vx + vw || r.Bottom < vy || r.Top > vy + vh;
        if (!placed || outside)
        {
            placed = true;
            int w = r.Right - r.Left, h = r.Bottom - r.Top;
            if (w <= 0) w = 900;
            if (h <= 0) h = 600;
            SetWindowPos(found, new IntPtr(-1), vx + (vw - w) / 2, vy + (vh - h) / 2, w, h, 0x0040);
        }
        else
        {
            SetWindowPos(found, new IntPtr(-1), 0, 0, 0, 0, 0x0001 | 0x0002 | 0x0040);
        }
        SetForegroundWindow(found);
    }
}
'@

Add-Type -TypeDefinition $src -Language CSharp

$result = ""
try {
  $result = [FolderPicker]::Pick($env:USE_TITLE, $env:USE_INITIAL)
} catch {
  [Console]::Error.WriteLine($_.Exception.Message)
  exit 1
}

[System.IO.File]::WriteAllText($env:USE_OUT, $result, (New-Object System.Text.UTF8Encoding($false)))
`
