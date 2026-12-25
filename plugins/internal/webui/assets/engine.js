"use strict";
const $ = s => document.querySelector(s);
// 内核把界面拆成了几张页，同一个脚本会被每张页加载：取不到的节点就跳过，不能抛。
const st = (sel, v) => setText(sel, v);
const esc = s => String(s ?? "").replace(/[&<>"']/g, c => ({"&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;"}[c]));
// Windows 路径不能裸着塞进内联 onclick：字符串里的 \U \A \. 会被当成 JS 转义序列，
// 反斜杠被吃掉，最后传成 "<用户目录>..." 这种坏路径。统一走 URI 编码。
const enc = s => encodeURIComponent(String(s ?? "")).replace(/'/g, "%27");
const dec = s => { try { return decodeURIComponent(String(s ?? "")); } catch(e){ return String(s ?? ""); } };
// q 生成「标题旁边的问号」：说明性小字一律收进悬停提示，不再常驻占一行。
// key 传中文原句（走字典），right=true 时气泡改挂右边，避免在窄容器里顶出去。
const q = (key, right) => `<span class="q${right ? " r" : ""}" tabindex="0" data-tip="${escAttr(t(key))}">?</span>`;
const fmtGB = b => !b ? "—" : (b/1073741824).toFixed(2) + " GB";
const fmtNum = n => (n||0).toLocaleString(LOCALE[LANG] || "zh-CN");
const fmtDur = s => { if(!s) return "—"; const m=Math.floor(s/60), h=Math.floor(m/60);
  return h? `${h}h${m%60}m` : (m? `${m}m${s%60}s` : `${s}s`); };
// 与后端 server.ExportSchema 对齐：导出文件里的 config_schema 就是这个数。
const EXPORT_SCHEMA = 1;

// ---------- 滚动位置 ----------
// 页面里到处是定时重绘，重绘不该带着滚动条一起跳。两条规则：
// 1) 重建 DOM 前后兜住内部滚动容器的 scrollTop 和整页 window.scrollY；
// 2) 同一个 hash 下重新载入（F5）回到刷新前的位置，换页仍从头开始。
const SCROLL_KEY = "use.scroll";
// 页面里会滚动的容器：整页之外，这些盒子也要能记住自己的位置。
const SCROLL_BOXES = ["modelWrap", "instWrap", "jobsWrap", "rtBody", "hubWrap"];
let scrollSaveTimer = null;

function keepScroll(run){
  const y = window.scrollY;
  const boxes = [];
  document.querySelectorAll(".scroll, .hub-scroll, .dir-list, #instWrap, #jobsWrap, #filesBox, #rtBody")
    .forEach(el => { if(el.scrollTop > 0) boxes.push([el, el.scrollTop]); });
  run();
  boxes.forEach(([el, t]) => { if(el.isConnected) el.scrollTop = t; });
  if(y > 0){
    // 新内容的高度要等一帧才稳定，立刻设置可能被夹到 0，补一帧再设一次。
    window.scrollTo({ top: y });
    requestAnimationFrame(() => window.scrollTo({ top: y }));
  }
}

function saveScroll(){
  try {
    const boxes = {};
    SCROLL_BOXES.forEach(id => {
      const el = document.getElementById(id);
      if(el && el.scrollTop > 0) boxes[id] = el.scrollTop;
    });
    sessionStorage.setItem(SCROLL_KEY, JSON.stringify({ h: location.hash, y: window.scrollY, boxes }));
  } catch(e){}
}

// capture 阶段才收得到内部容器的 scroll（scroll 不冒泡）。
document.addEventListener("scroll", () => {
  clearTimeout(scrollSaveTimer);
  scrollSaveTimer = setTimeout(saveScroll, 150);
}, true);

// 只在同一个 hash 下恢复：换页时用户预期是从头看。
function restoreScroll(){
  try {
    const s = JSON.parse(sessionStorage.getItem(SCROLL_KEY) || "null");
    if(!s || s.h !== location.hash) return;
    SCROLL_BOXES.forEach(id => {
      const el = document.getElementById(id);
      const t = s.boxes && s.boxes[id] || 0;
      if(el && t > 0) el.scrollTop = t;
    });
    if(s.y > 0) requestAnimationFrame(() => requestAnimationFrame(() => window.scrollTo({ top: s.y })));
  } catch(e){}
}

// ---------- 多语言 ----------
// key 直接用中文原文：中文模式下零成本，英文模式查表翻译；没收录的串原样显示。
const EN = {
  "已保存": "Saved",
  "该标识已经存在": "That ID is already in use",
  "编辑": "Edit",
  "还没有可用的模型社区，请到设置里添加插件": "No model community is available. Add one in Settings.",
  "魔塔社区也是插件：删掉它模型库就没有来源了；想加回来，命令填 unionstudio-hub-modelscope.exe。": "ModelScope is a plugin too: removing it leaves the gallery without a source. To add it back, set the command to unionstudio-hub-modelscope.exe.",
  "留空表示不修改": "Leave blank to keep the current one",
  "留空表示不需要": "Leave blank if not needed",
  "确定删除这个插件？": "Delete this plugin?",
  "模型社区插件": "Model hub plugins",
  "用外部程序接入其它模型社区，保存后立即出现在仓库页的来源里": "Plug in other model hubs with an external program; the source shows up as soon as you save",
  "还没有接入插件": "No plugins yet",
  "标识": "ID",
  "显示名": "Display name",
  "参数（每行一个）": "Arguments (one per line)",
  "令牌": "Token",
  "超时（秒）": "Timeout (s)",
  "添加插件": "Add plugin",
  "插件协议见 docs/hub-plugins.md：读一行 JSON 请求，写一行 JSON 响应。": "Protocol: see docs/hub-plugins.md — read one JSON request line, write one JSON response line.",
  "已加载": "Loaded",
  "加载失败": "Failed to load",
  "启用": "Enable",
  "停用": "Disable",
  "来源": "Source",
  "没有可用来源": "No source available",
  "标识要填字母、数字、下划线或短横线": "ID may only contain letters, digits, underscore and hyphen",
  "命令不能为空": "Command is required",
  "每行一个参数，直接传给插件进程": "One argument per line, passed straight to the plugin process",
  "全部": "All",
  "收藏": "Starred",
  "异常": "Broken",
  "能力": "Capabilities",
  "快速加载": "Quick load",
  "按名称": "By name",
  "按大小": "By size",
  "按上下文": "By context",
  "按最近使用": "By last used",
  "按名称 / 架构 / 量化 / 路径过滤": "Filter by name / arch / quant / path",
  "共 {n} 个模型": "{n} models",
  "总占用 {s}": "{s} total",
  "用已保存或推荐参数直接加载，不弹参数面板": "Load with saved or recommended settings, no dialog",
  "同目录带有视觉投影（mmproj），可以直接输入图片": "A vision projector (mmproj) sits next to it, so images are accepted",
  "还没有模型目录，先在上面添加一个存放 GGUF 的文件夹": "No model folder yet — add one above and point it at your GGUF files",
  "这个模型已经在运行了": "This model is already running",
  "正在用{src}参数加载…": "Loading with {src} settings…",
  "保存的": "saved",
  "推荐的": "recommended",
  "没有找到运行中的实例": "No running instance for this model",
  "收藏置顶": "Pin starred",
  "按量化": "By quantization",
  "匹配": "matched",
  "全选本页": "Select page",
  "已选 0": "0 selected",
  "已选 {n}": "{n} selected",
  "批量加载": "Load selected",
  "批量卸载": "Unload selected",
  "取消选择": "Clear selection",
  "正在批量加载 {n} 个模型…": "Loading {n} models…",
  "正在批量卸载 {n} 个模型…": "Unloading {n} models…",
  "完成 {ok} 个，失败 {bad} 个": "{ok} done, {bad} failed",
  "已完成 {ok} 个": "{ok} done",
  "加载更多（还有 {n} 个）": "Load more ({n} left)",
  "参数预设": "Presets",
  "同一个模型可以存多套，切换即用": "Keep several sets per model and switch anytime",
  "套用预设": "Apply preset",
  "默认（点加载时用的那套）": "Default (used when you press Load)",
  "另存为": "Save as",
  "新预设名字，留空则不另存": "New preset name, leave blank to skip",
  "存为预设": "Save preset",
  "删除所选": "Delete selected",
  "先填一个预设名字": "Enter a preset name first",
  "先在上面的下拉里选中要删除的预设": "Pick a preset to delete first",
  "已保存预设 {n}": "Preset “{n}” saved",
  "已删除预设 {n}": "Preset “{n}” deleted",
  "已套用预设 {n}": "Applied preset “{n}”",
  "已切回默认参数": "Back to default settings",
  "删除预设 {n}？": "Delete preset “{n}”?",
  "预设的": "preset",
  "视觉（可输入图片）": "Vision (accepts images)",
  "纯文本（文字对话）": "Text only (chat)",
  "已加载，正在运行": "Loaded and serving",
  "本地模型运行时": "Local model runtime",
  "工作区": "Workspace",
  "切换语言": "Switch language",
  "全局面板": "Dashboard",
  "运行时": "Runtime",
  "模型仓库": "Model repository",
  "选择模型目录": "Choose a model folder",
  "选择运行时目录": "Choose a runtime folder",
  "打开目录选择器失败：": "Could not open the folder picker: ",
  "已经有一个选择窗口在等操作": "A folder picker is already open",
  "总上下文长度": "Total context",
  "按并行数均分": "split across slots",
  "并行数": "Parallel slots",
  "同一模型同时处理几个请求": "requests served at once",
  "批大小": "Batch size",
  "prompt 一次处理的 token 数": "tokens per prompt pass",
  "物理批上限": "Physical batch",
  "实际显存批次": "VRAM-sized micro batch",
  "GPU 层": "GPU layers",
  "Flash Attention": "Flash attention",
  "温度": "Temperature",
  "重复惩罚": "Repeat penalty",
  "随机种子": "Seed",
  "-1 表示随机": "-1 means random",
  "视觉投影": "Vision projector",
  "正在读取本机推荐参数…": "Reading recommended settings for this machine…",
  "已带出保存的参数": "Saved settings applied",
  "恢复推荐值": "Reset to recommended",
  "清除保存": "Clear saved",
  "已清除保存的参数": "Saved settings cleared",
  "已恢复推荐值": "Recommended values restored",
  "基础": "Basics",
  "显存与批处理": "VRAM & batching",
  "模型上限 {n}": "model limit {n}",
  "卸载层数": "Layers to offload",
  "auto（运行时决定）": "auto (decided at runtime)",
  "开启": "on",
  "KV 缓存类型 · K": "KV cache type · K",
  "KV 缓存类型 · V": "KV cache type · V",
  "f16（默认）": "f16 (default)",
  "q8_0（省一半显存）": "q8_0 (half the VRAM)",
  "q4_0（最省）": "q4_0 (smallest)",
  "采样": "Sampling",
  "多模态": "Multimodal",
  "留空表示纯文本模型": "leave empty for text-only models",
  "扩展参数": "Extra arguments",
  "覆盖这个模型的默认参数": "Overwrite this model's default parameters",
  "不勾选则这组参数只作用于本次实例": "Leave it off and these settings apply to this instance only",
  "跟随全局默认": "Follow the global default",
  "运行中的实例": "Running instances",
  "上下文 / 并行": "Context / parallel",
  "再加载一份": "Load another",
  "已停止 {n} 份实例": "Stopped {n} instance(s)",
  "已提交加载，但参数没保存：{e}": "Load submitted, but settings were not saved: {e}",
  "按本机环境推荐：上下文 {c}、并行 {p}、批 {b}/{ub}、{g}": "Recommended for this machine: context {c}, parallel {p}, batch {b}/{ub}, {g}",
  "全部层卸载到 GPU": "all layers on GPU",
  "交给运行时判断": "left to the runtime",
  "没有检测到显卡信息，按保守值推荐": "No GPU detected; using conservative values",
  "连接中…": "Connecting…",
  "已连接": "Connected",
  "连接中断": "Disconnected",
  "与 USE 后端的连接正常": "Connected to the USE backend",
  "无法连接 USE 后端，正在重试": "Cannot reach the USE backend, retrying",
  "本地模型": "Local models",
  "已加载实例": "Loaded instances",
  "并发上限": "Concurrency cap",
  "各实例并行数之和": "Sum of per-instance parallelism",
  "还没有加载任何模型": "No models loaded yet",
  "保存": "Save",
  "读取中…": "Loading…",
  "模型搜索目录": "Model search folders",
  "模型库": "Model library",
  "探测模型": "Detect models",
  "按名称 / 架构 / 量化过滤": "Filter by name / arch / quant",
  "扫描中…": "Scanning…",
  "检索模型": "Search models",
  "从模型社区检索并下载到模型目录": "From ModelScope; downloads land in your model folder",
  "未检索": "Not searched",
  "搜索模型…": "Search ModelScope…",
  "仅 GGUF": "GGUF only",
  "搜索": "Search",
  "输入关键词检索模型": "Type a keyword to search ModelScope",
  "从左侧选择一个模型查看详情": "Pick a model on the left to see details",
  "受限仓库才需要，留空只用公开接口": "Only for gated repos; leave empty for the public API",
  "下载任务": "Downloads",
  "清理已完成": "Clear finished",
  "暂无下载任务": "No download tasks",
  "模型目录": "Model folders",
  "运行时搜索目录": "Runtime search folders",
  "使用的运行时": "Active runtime",
  "绑定地址": "Bind address",
  "请填写绑定地址，例如 127.0.0.1": "Enter a bind address, e.g. 127.0.0.1",
  "端口需在 1..65535 之间": "Port must be between 1 and 65535",
  "同时驻留的模型数上限": "Max models loaded at once",
  "这里限制同时驻留几个模型。": "This caps how many models can stay resident at once.",
  "加载超时（秒）": "Load timeout (s)",
  "添加目录": "Add folder",
  "移除": "Remove",
  "重新检测全部": "Rescan all",
  "可用": "Usable",
  "不可用": "Unusable",
  "空闲": "Idle",
  "运行中": "Running",
  "未加载模型": "No model loaded",
  "未找到 llama-server": "No llama-server found",
  "未配置": "Not configured",
  "已就绪": "Ready",
  "加载": "Load",
  "加载中…": "Loading…",
  "停止": "Stop",
  "卸载": "Unload",
  "卸载中": "Unloading",
  "重新加载": "Reload",
  "重名": "Name clash",
  "注意": "Note",
  "{n} 个版本": "{n} versions",
  "仅原始权重": "Raw weights only",
  "已显示 {a} 个模型 · 共 {b} 个仓库": "{a} models shown · {b} repos total",
  "共 {a} 个模型 · {b} 个仓库": "{a} models · {b} repos",
  "这个模型的其他版本": "Other versions of this model",
  "这是原始权重，USE 加载不了；这个模型的 GGUF 版本可以直接下载：": "These are raw weights, which USE cannot load. Download a GGUF version of this model instead:",
  "这是原始权重（safetensors），魔搭上没有找到同一模型的 GGUF 版本，USE 只能加载 GGUF。": "These are raw weights (safetensors). No GGUF version of this model was found on ModelScope; USE can only load GGUF.",
  "提示": "Tip",
  "重要": "Important",
  "警告": "Warning",
  "小心": "Caution",
  "内容不同": "different content",
  "同名的另一个文件：": "Another file with the same name: ",
  "已卸载": "Unloaded",
  "已卸载 ": "Unloaded ",
  "卸载实例 {a}？正在进行的请求会中断。": "Unload instance {a}? In-flight requests will be cut.",
  "状态未知": "Unknown",
  "后端无响应": "Backend not responding",
  "与 USE 后端的连接断开，拿不到实例状态；恢复后会自动刷新。": "Lost the connection to the USE backend, so instance state is unknown. It refreshes by itself once the backend is back.",
  "启动进程": "Starting process",
  "读取模型信息": "Reading metadata",
  "加载权重": "Loading weights",
  "分配上下文": "Allocating context",
  "启动服务": "Starting server",
  "详情": "Details",
  "日志": "Logs",
  "移除实例": "Remove",
  "上下文": "Context",
  "GPU 层数": "GPU layers",
  "端口": "Port",
  "下载": "Download",
  "复制仓库名": "Copy repo name",
  "查看文件": "Files",
  "在魔搭打开": "Open on ModelScope",
  "量化档位": "Quantization",
  "搜索失败": "Search failed",
  "保存失败": "Save failed",
  "保存成功": "Saved",
  "请输入关键词": "Enter a keyword",
  "没有找到模型，换个关键词试试": "Nothing found, try another keyword",
  "加载更多": "Load more",
  "已全部显示": "All shown",
  "复制失败": "Copy failed",
  "已复制": "Copied",
  "取消": "Cancel",
  "确定": "OK",
  "关闭": "Close",
  "配置文件": "Config file",
  "路径": "Path",
  "大小": "Size",
  "操作": "Actions",
  "状态": "Status",
  "模型": "Model",
  "名称": "Name",
  "架构": "Arch",
  "量化": "Quant",
  "版本": "Version",
  "后端": "Backend",
  "最近修改": "Modified",
  "暂无数据": "No data",
  "失败": "Failed",
  "完成": "Done",
  "正在下载": "Downloading",
  "已取消": "Cancelled",
  "等待中": "Waiting",
  // —— 运行时页 ——
  "已重新检测运行时": "Runtime re-detected",
  "从模型社区检索并下载 GGUF": "Search ModelScope and download GGUF",
  "读取失败：": "Read failed: ",
  "例如 <运行时目录>": "e.g. <运行时目录>",
  "还没有找到 llama-server，先在上面添加搜索目录": "No llama-server found yet — add a search folder above",
  "也可以直接指定运行时路径": "Or point directly to a runtime",
  "高级：手动指定运行时路径": "Advanced: point at a runtime directly",
  "还没有添加运行时搜索目录": "No search directory added yet",
  "请输入目录路径": "Enter a folder path",
  "已保存，并把 {d} 加入运行时搜索目录": "Saved, and added {d} to the runtime search folders",
  "运行时配置已保存": "Runtime settings saved",
  "已切换运行时：{n}": "Runtime switched: {n}",
  // —— 模型管理 ——
  "保存后会重新扫描；分片模型按 -0000N-of-0000M 归为一个。": "Saved folders are rescanned; shards named -0000N-of-0000M count as one model.",
  "正在保存并探测…": "Saving and scanning…",
  "目录已更新，正在探测模型": "Folders updated, scanning for models",
  "还没有添加目录，模型库为空": "No folders yet; the model library is empty",
  "例如 <模型目录>": "e.g. <model folder>",
  "模型目录已保存": "Model folders saved",
  "个本地模型": "local models",
  "扫描失败：": "Scan failed: ",
  "没有匹配的模型": "No matching models",
  "已加载": "Loaded",
  "元数据异常": "Bad metadata",
  "分片": "shard",
  "加载中": "Loading",
  "已停止": "Stopped",
  "异常退出": "Crashed",
  "每槽": "per slot",
  "并行": "Parallel",
  "运行": "Uptime",
  "停止实例 {a}？正在进行的请求会中断。": "Stop instance {a}? In-flight requests will be cut.",
  "已停止 ": "Stopped ",
  // —— 加载模型 / 详情 / 日志 ——
  "模型不存在": "Model not found",
  "加载模型": "Load model",
  "未知量化": "unknown quant",
  "（模型上限 {n}）": " (model max {n})",
  "模型上限": "Model max",
  "auto（由 llama.cpp 决定）": "auto (decided by llama.cpp)",
  "max（全部卸载到 GPU）": "max (offload everything to GPU)",
  "指定层数": "Custom layer count",
  "层数": "layers",
  "并行数（-np，同一模型同时处理几个请求）": "Parallel slots (-np, requests handled per model)",
  "留空自动分配": "empty = auto-assign",
  "开始加载": "Start loading",
  "权重 {w}": "Weights {w}",
  " + KV 约 {kv} GB（粗估，按 {n} 层 × 2K 维度）": " + KV ~{kv} GB (rough: {n} layers × 2K dim)",
  " + KV 未知（缺 block_count）": " + KV unknown (block_count missing)",
  " ≈ <b>{gb} GB</b>；每个并行槽可分到 <b>{per}</b> tokens 上下文": " ≈ <b>{gb} GB</b>; each slot gets <b>{per}</b> tokens of context",
  "已提交加载，等待就绪…": "Load submitted, waiting for ready…",
  "（暂无日志）": "(no logs yet)",
  "模型详情": "Model details",
  "上下文上限": "Max context",
  "嵌入维度": "Embedding dim",
  "专家数": "Experts",
  "词表": "Vocab",
  "未配置目录": "No folder configured",
  "就绪": "ready",
  "实例": "instances",
  "已选中的运行时：": "Selected runtime: ",
  "仅表示默认用哪个，加载模型时才会启动进程": "Only the default choice; the process starts when a model loads",
  "没有可用的 llama-server": "No usable llama-server",
  // —— 模型市场 ——
  "检索中…": "Searching…",
  "命中 ": "Hits: ",
  "仅 GGUF · ": "GGUF only · ",
  "已显示 {a} / {b}": "Showing {a} / {b}",
  "共 {n} 条，已全部显示": "{n} results, all shown",
  "视觉": "Vision",
  "工具调用": "Tool use",
  "推理": "Reasoning",
  "{rel}更新": "Updated {rel}",
  "更新时间未知": "Update time unknown",
  "在魔搭打开 ↗": "Open on ModelScope ↗",
  "该仓库没有填写简介": "This repo has no description",
  "下载 {sz}": "Download {sz}",
  "{q} 个量化档位 · 共 {f} 个文件 · 下载到 ": "{q} quant levels · {f} files · downloading to ",
  "未配置模型目录": "no model folder configured",
  " · 该档位为分片模型，会依次下载全部分片": " · sharded model; all shards will be downloaded in turn",
  "该 GGUF 仓库没有登记量化列表，可以查看仓库里的全部文件手动选择。": "This GGUF repo has no quant list; browse all files to pick manually.",
  "这不是 GGUF 仓库（魔搭上多为原始 safetensors 权重），USE 只能加载 GGUF，建议换名字里带 GGUF 的仓库。": "Not a GGUF repo (most ModelScope repos are raw safetensors); USE can only load GGUF — try a repo with GGUF in its name.",
  "该仓库没有提供 README": "This repo has no README",
  "已复制 {repo}": "Copied {repo}",
  " 分钟前": " min ago",
  " 小时前": " h ago",
  " 天前": " d ago",
  " 个月前": " mo ago",
  " 年前": " y ago",
  "文件列表": "Files",
  "下载目录：": "Download folder: ",
  "文件": "File",
  "下载全部勾选的 GGUF": "Download all ticked GGUF files",
  "开始下载 {f}": "Started downloading {f}",
  "没有勾选文件": "No files ticked",
  "下载中": "Downloading",
  "已完成": "Done",
  "未知": "unknown",
  // —— 错误原因 ——
  "缺少 DLL 依赖": "Missing DLL dependency",
  "DLL 位数不匹配": "DLL bitness mismatch",
  "不是可执行文件，或位数不符": "Not an executable, or wrong bitness",
  "DLL 初始化失败": "DLL init failed",
  "没有执行权限": "Permission denied",
  "路径格式不正确": "Invalid path",
  "文件不存在": "File not found",
  "启动超时": "Startup timeout",
  "请求超时，后端可能正忙": "Request timed out — the backend may be busy",
  // —— 模型详情页 ——
  "最近": "Recent",
  "最近使用": "Last used",
  "返回模型库": "Back to library",
  "模型信息": "Model info",
  "用它加载": "Load with this",
  "删除": "Delete",
  "批": "Batch",
  "名称": "Name",
  "未加载": "Not loaded",
  "从未加载": "Never loaded",
  "刚刚": "just now",
  "{n} 分钟前": "{n} min ago",
  "{n} 小时前": "{n} h ago",
  "{n} 天前": "{n} d ago",
  "分片 {a}/{b}": "shard {a}/{b}",
  "默认（保存的那套）": "Default (saved)",
  "同一个模型可以存多套，切到哪套就用哪套加载": "Several parameter sets per model; load with whichever you pick",
  "还没有存过参数，点「加载」调好参数后另存为预设": "No parameters saved yet — tune them in Load, then save as a preset",
  "推荐值：上下文 {c}、并行 {p}、批 {b}/{ub}": "Recommended: context {c}, parallel {p}, batch {b}/{ub}",
  "正在用预设 {n} 加载…": "Loading with preset {n}…",
  "正在用默认参数加载…": "Loading with default parameters…",
  "删除预设 {n}？": "Delete preset {n}?",
  "已删除预设 {n}": "Preset {n} deleted",
  "下载完成 {f}": "Download finished: {f}",
  "正在下载 {n} 个模型到模型目录": "Downloading {n} model file(s) into the model folder",
  "点选即生效并写入配置，不用再点保存": "Picking one applies and saves immediately — no separate save needed",
  "使用中": "In use",
  "已切换并保存运行时：{n}": "Runtime switched and saved: {n}",
  "当前使用": "Currently in use",
  "还没确定": "Not set yet",
  "不可用": "Unavailable",
  "正在驻留 {n} 个模型": "{n} model(s) resident right now",
  "当前没有 llama-server 进程在跑": "No llama-server process running",
  "全部卸载": "Unload all",
  "已全部卸载": "All unloaded",
  "确认卸载 {n} 个": "Confirm unload {n}",
  "正在卸载…": "Unloading…",
  "再点一次确认卸载 {n} 个实例": "Click again to confirm unloading {n} instance(s)",
  "有 {n} 个卸载失败：{e}": "{n} failed to unload: {e}",
  "保存下面的设置": "Save settings below",
  "高级：端口与运行时": "Advanced: port and runtime",
  "留空则用模型文件名": "Defaults to the model file name",
  "实例端口": "Instance port",
  "导出配置": "Export config",
  "设置": "Settings",
  "界面语言": "Interface language",
  "显存占用": "VRAM usage",
  "模型社区": "ModelScope",
  "服务信息": "Service",
  "构建时间": "Built",
  "运行时长": "Uptime",
  "监听地址": "Listening on",
  "模型占用": "Model storage",
  "模型概览": "Library at a glance",
  "视觉模型": "Vision models",
  "最近加载": "Recently used",
  "异常模型": "Broken models",
  "在线": "Online",
  "离线": "Offline",
  "未知": "Unknown",
  "显卡": "GPU",
  "没有探测到 NVIDIA 显卡": "No NVIDIA GPU detected",
  "个目录": "dirs",
  "个模型": "models",
  "进行中": "running",
  "离线：连不上模型社区，检索和下载稍后再试。本地模型、加载与运行不受影响。": "Offline: cannot reach ModelScope, retry search and download later. Local models, loading and running are unaffected.",
  "并行数": "Parallel slots",
  "配置导入 / 导出": "Config import / export",
  "导入配置": "Import config",
  "配置结构": "schema",
  "应用": "Apply",
  "正在应用…": "Applying…",
  "导入成功": "Configuration imported",
  "将覆盖以下设置": "These settings will be overwritten",
  "没有变化，配置一致": "No differences — same as current",
  "文件不是合法 JSON": "File is not valid JSON",
  "读不了这个文件": "Cannot read this file",
  "绑定地址 / 端口": "Bind address / port",
  "运行时路径": "Runtime path",
  "运行时搜索目录": "Runtime search dirs",
  "加载超时": "Load timeout",
  "显存预留档位": "VRAM headroom",
  "无限制（0%）": "Unlimited (0%)",
  "宽松（10%）": "Relaxed (10%)",
  "正常（35%）": "Normal (35%)",
  "谨慎（40%）": "Cautious (40%)",
  "严格（50%）": "Strict (50%)",
  "OpenAI 入口": "OpenAI endpoint",
  "还没选定": "Not selected",
  "下载位置": "Download location",
  "下载目录": "Download folder",
  "留空就用第一个模型目录": "Leave empty to use the first model folder",
  "浏览…": "Browse…",
  "已保存下载位置": "Download location saved",
  "删除文件": "Delete file",
  "将删除 {f} 以及同目录下同名的分片文件，模型库里的这条记录随后也会消失。": "Deletes {f} and its shard files in the same folder. The entry also disappears from the model library.",
  "已删除 {n} 个文件": "Deleted {n} file(s)",
  "已清理 {n} 条已完成任务": "Cleared {n} finished task(s)",
  "没有可清理的任务": "Nothing to clear",
  "打开目录选择器失败": "Could not open the folder picker",
};

// USE 的译文先覆盖导航、按钮、字段与状态这类每天都要看的文案；
// 长说明句暂时回退英文，后续再补齐。
const RU = {
  "已保存": "Сохранено",
  "该标识已经存在": "Такой идентификатор уже используется",
  "编辑": "Изменить",
  "还没有可用的模型社区，请到设置里添加插件": "Нет доступного сообщества моделей. Добавьте плагин в настройках.",
  "魔塔社区也是插件：删掉它模型库就没有来源了；想加回来，命令填 unionstudio-hub-modelscope.exe。": "Сообщество ModelScope — тоже плагин: удалив его, галерея останется без источника. Чтобы вернуть, укажите команду unionstudio-hub-modelscope.exe.",
  "留空表示不修改": "Оставьте пустым, чтобы не менять",
  "留空表示不需要": "Оставьте пустым, если не нужно",
  "确定删除这个插件？": "Удалить этот плагин?",
  "模型社区插件": "Плагины сообществ моделей",
  "用外部程序接入其它模型社区，保存后立即出现在仓库页的来源里": "Подключите другие сообщества внешней программой — источник появится сразу после сохранения",
  "还没有接入插件": "Плагинов пока нет",
  "标识": "Идентификатор",
  "显示名": "Отображаемое имя",
  "参数（每行一个）": "Аргументы (по одному в строке)",
  "令牌": "Токен",
  "超时（秒）": "Таймаут (с)",
  "添加插件": "Добавить плагин",
  "插件协议见 docs/hub-plugins.md：读一行 JSON 请求，写一行 JSON 响应。": "Протокол: см. docs/hub-plugins.md — читать одну строку JSON-запроса, писать одну строку JSON-ответа.",
  "已加载": "Загружен",
  "加载失败": "Ошибка загрузки",
  "启用": "Включить",
  "停用": "Отключить",
  "来源": "Источник",
  "没有可用来源": "Нет доступных источников",
  "标识要填字母、数字、下划线或短横线": "Идентификатор: только буквы, цифры, подчёркивание и дефис",
  "命令不能为空": "Укажите команду",
  "每行一个参数，直接传给插件进程": "По одному аргументу в строке, передаются процессу плагина",
  "全部": "Все",
  "全局面板": "Панель",
  "运行时": "Среда выполнения",
  "模型库": "Библиотека моделей",
  "模型仓库": "Репозиторий моделей",
  "设置": "Настройки",
  "界面语言": "Язык интерфейса",
  "本地模型运行时": "Локальная среда моделей",
  "工作区": "Рабочая область",
  "本地模型": "Локальные модели",
  "已加载实例": "Загруженные экземпляры",
  "并发上限": "Лимит параллелизма",
  "各实例并行数之和": "Сумма параллелизма экземпляров",
  "空闲": "Свободно",
  "运行中": "Работает",
  "未加载模型": "Модель не загружена",
  "未找到 llama-server": "llama-server не найден",
  "未配置": "Не настроено",
  "已就绪": "Готово",
  "加载中…": "Загрузка…",
  "卸载中": "Выгрузка…",
  "重新加载": "Перезагрузить",
  "重名": "Совпадение имён",
  "注意": "Внимание",
  "{n} 个版本": "{n} версий",
  "仅原始权重": "Только исходные веса",
  "已显示 {a} 个模型 · 共 {b} 个仓库": "Показано моделей: {a} · всего репозиториев: {b}",
  "共 {a} 个模型 · {b} 个仓库": "Моделей: {a} · репозиториев: {b}",
  "这个模型的其他版本": "Другие версии этой модели",
  "这是原始权重，USE 加载不了；这个模型的 GGUF 版本可以直接下载：": "Это исходные веса, USE их не загрузит. Скачайте GGUF-версию этой модели:",
  "这是原始权重（safetensors），魔搭上没有找到同一模型的 GGUF 版本，USE 只能加载 GGUF。": "Это исходные веса (safetensors). GGUF-версия этой модели на ModelScope не найдена; USE загружает только GGUF.",
  "提示": "Подсказка",
  "重要": "Важно",
  "警告": "Предупреждение",
  "小心": "Осторожно",
  "内容不同": "другое содержимое",
  "同名的另一个文件：": "Другой файл с таким же именем: ",
  "异常退出": "Аварийно завершился",
  "已卸载": "Выгружено",
  "状态未知": "Состояние неизвестно",
  "与 USE 后端的连接断开，拿不到实例状态；恢复后会自动刷新。": "Связь с бэкендом USE потеряна, состояние экземпляров неизвестно. После восстановления обновится автоматически.",
  "后端无响应": "Бэкенд не отвечает",
  "保存": "Сохранить",
  "取消": "Отмена",
  "确定": "ОК",
  "关闭": "Закрыть",
  "删除": "Удалить",
  "移除": "Убрать",
  "加载": "Загрузить",
  "停止": "Остановить",
  "卸载": "Выгрузить",
  "全部卸载": "Выгрузить все",
  "探测模型": "Найти модели",
  "添加目录": "Добавить папку",
  "重新检测全部": "Проверить заново",
  "搜索": "Поиск",
  "加载更多": "Показать ещё",
  "保存下面的设置": "Сохранить настройки ниже",
  "批量加载": "Загрузить выбранные",
  "批量卸载": "Выгрузить выбранные",
  "取消选择": "Снять выбор",
  "快速加载": "Быстрая загрузка",
  "清理已完成": "Очистить завершённые",
  "已复制": "Скопировано",
  "复制失败": "Не удалось скопировать",
  "状态": "Статус",
  "模型": "Модель",
  "名称": "Имя",
  "架构": "Архитектура",
  "量化": "Квантование",
  "大小": "Размер",
  "路径": "Путь",
  "操作": "Действия",
  "版本": "Версия",
  "端口": "Порт",
  "上下文": "Контекст",
  "模型目录": "Папки моделей",
  "运行时搜索目录": "Папки поиска среды",
  "使用的运行时": "Активная среда",
  "绑定地址": "Адрес привязки",
  "同时驻留的模型数上限": "Максимум загруженных моделей",
  "加载超时（秒）": "Таймаут загрузки (с)",
  "配置文件": "Файл конфигурации",
  "模型上限": "Лимит модели",
  "并行数": "Параллельные слоты",
  "温度": "Температура",
  "已连接": "Подключено",
  "连接中断": "Соединение потеряно",
  "连接中…": "Подключение…",
  "已加载": "Загружено",
  "未加载": "Не загружено",
  "加载中": "Загрузка",
  "失败": "Ошибка",
  "完成": "Готово",
  "等待中": "Ожидание",
  "正在下载": "Загрузка",
  "已完成": "Завершено",
  "暂无数据": "Нет данных",
  "还没有加载任何模型": "Модели ещё не загружены",
  "没有可用的 llama-server": "Нет доступного llama-server",
  "请填写绑定地址，例如 127.0.0.1": "Укажите адрес привязки, например 127.0.0.1",
  "端口需在 1..65535 之间": "Порт должен быть от 1 до 65535",
  "运行时配置已保存": "Настройки среды сохранены",
  "模型目录已保存": "Папки моделей сохранены",
  "正在保存并探测…": "Сохранение и поиск…",
  "检索中…": "Поиск…",
  "请输入关键词": "Введите ключевое слово",
  "没有找到模型，换个关键词试试": "Ничего не найдено, попробуйте другой запрос",
  "搜索失败": "Ошибка поиска",
  "保存失败": "Не удалось сохранить",
  "保存成功": "Сохранено",
  "导出配置": "Экспорт конфигурации",
  "下载任务": "Загрузки",
  "暂无下载任务": "Задач загрузки нет",
  "从模型社区检索并下载 GGUF": "Поиск и загрузка GGUF с ModelScope",
  "模型搜索目录": "Папки поиска моделей",
  "也可以直接指定运行时路径": "Можно указать путь к среде выполнения напрямую",
  "仅 GGUF": "Только GGUF",
  "从左侧选择一个模型查看详情": "Выберите модель слева, чтобы увидеть подробности",
  "例如 <运行时目录>": "например <运行时目录>",
  "例如 <模型目录>": "например <папка модели>",
  "全选本页": "Выбрать всё на странице",
  "最近": "Недавние",
  "受限仓库才需要，留空只用公开接口": "Нужен только для закрытых репозиториев; пусто — только публичный API",
  "搜索模型…": "Поиск на ModelScope…",
  "已选 0": "Выбрано 0",
  "异常": "Сбой",
  "扫描中…": "Сканирование…",
  "按上下文": "По контексту",
  "按最近使用": "По недавним",
  "按名称": "По имени",
  "按名称 / 架构 / 量化 / 路径过滤": "Фильтр по имени / архитектуре / квантованию / пути",
  "按大小": "По размеру",
  "按量化": "По квантованию",
  "收藏": "В избранное",
  "收藏置顶": "Избранные сверху",
  "从模型社区检索并下载到模型目录": "С ModelScope, можно загрузить сразу в папку моделей",
  "检索模型": "Поиск моделей",
  "模型详情": "О модели",
  "视觉": "Зрение",
  "读取中…": "Чтение…",
  "输入关键词检索模型": "Поиск моделей на ModelScope",
  "返回模型库": "Назад в библиотеку",
  "显存占用": "Занято VRAM",
  "模型社区": "ModelScope",
  "服务信息": "Сервис",
  "构建时间": "Сборка",
  "运行时长": "Время работы",
  "监听地址": "Прослушивание",
  "模型占用": "Объём моделей",
  "模型概览": "Обзор библиотеки",
  "视觉模型": "Модели со зрением",
  "最近加载": "Недавно использованные",
  "异常模型": "Сломанные модели",
  "在线": "В сети",
  "离线": "Офлайн",
  "未知": "Неизвестно",
  "显卡": "GPU",
  "没有探测到 NVIDIA 显卡": "NVIDIA GPU не обнаружен",
  "个目录": "каталогов",
  "个模型": "моделей",
  "进行中": "выполняется",
  "离线：连不上模型社区，检索和下载稍后再试。本地模型、加载与运行不受影响。": "Офлайн: ModelScope недоступен, повторите поиск и загрузку позже. Локальные модели, загрузка и работа не затронуты.",
  "并行数": "Параллельных слотов",
  "配置导入 / 导出": "Импорт / экспорт конфигурации",
  "导入配置": "Импорт конфигурации",
  "配置结构": "схема",
  "应用": "Применить",
  "正在应用…": "Применяется…",
  "导入成功": "Конфигурация импортирована",
  "将覆盖以下设置": "Перезапишутся следующие параметры",
  "没有变化，配置一致": "Различий нет — совпадает с текущей",
  "文件不是合法 JSON": "Файл не является корректным JSON",
  "读不了这个文件": "Не удалось прочитать файл",
  "绑定地址 / 端口": "Адрес / порт",
  "运行时路径": "Путь к рантайму",
  "运行时搜索目录": "Каталоги поиска рантаймов",
  "加载超时": "Таймаут загрузки",
  "显存预留档位": "Резерв видеопамяти",
  "无限制（0%）": "Без ограничений (0%)",
  "宽松（10%）": "Свободно (10%)",
  "正常（35%）": "Обычно (35%)",
  "谨慎（40%）": "Осторожно (40%)",
  "严格（50%）": "Строго (50%)",
  "OpenAI 入口": "Точка OpenAI",
  "还没选定": "Не выбрано",
  "还没有添加运行时搜索目录": "Каталоги поиска ещё не добавлены",
  "高级：手动指定运行时路径": "Дополнительно: указать путь к среде выполнения",
  "这里限制同时驻留几个模型。": "Здесь задаётся, сколько моделей может одновременно находиться в памяти.",
  "下载位置": "Папка загрузки",
  "下载目录": "Папка загрузки",
  "留空就用第一个模型目录": "Пусто — первая папка моделей",
  "浏览…": "Обзор…",
  "已保存下载位置": "Папка загрузки сохранена",
  "删除文件": "Удалить файл",
  "将删除 {f} 以及同目录下同名的分片文件，模型库里的这条记录随后也会消失。": "Будут удалены {f} и его части в той же папке. Запись также исчезнет из библиотеки моделей.",
  "已删除 {n} 个文件": "Удалено файлов: {n}",
  "已清理 {n} 条已完成任务": "Очищено завершённых задач: {n}",
  "没有可清理的任务": "Нечего очищать",
  "打开目录选择器失败": "Не удалось открыть выбор папки",
};

const FR = {
  "已保存": "Enregistré",
  "该标识已经存在": "Cet identifiant existe déjà",
  "编辑": "Modifier",
  "还没有可用的模型社区，请到设置里添加插件": "Aucune communauté de modèles disponible. Ajoutez un plugin dans les réglages.",
  "魔塔社区也是插件：删掉它模型库就没有来源了；想加回来，命令填 unionstudio-hub-modelscope.exe。": "ModelScope est aussi un plugin : le supprimer laisse la galerie sans source. Pour le rétablir, mettez unionstudio-hub-modelscope.exe comme commande.",
  "留空表示不修改": "Laisser vide pour conserver",
  "留空表示不需要": "Laisser vide si inutile",
  "确定删除这个插件？": "Supprimer ce plugin ?",
  "模型社区插件": "Plugins de dépôts de modèles",
  "用外部程序接入其它模型社区，保存后立即出现在仓库页的来源里": "Connectez d'autres dépôts via un programme externe ; la source apparaît dès l'enregistrement",
  "还没有接入插件": "Aucun plugin pour l'instant",
  "标识": "Identifiant",
  "显示名": "Nom affiché",
  "参数（每行一个）": "Arguments (un par ligne)",
  "令牌": "Jeton",
  "超时（秒）": "Délai (s)",
  "添加插件": "Ajouter un plugin",
  "插件协议见 docs/hub-plugins.md：读一行 JSON 请求，写一行 JSON 响应。": "Protocole : voir docs/hub-plugins.md — lire une ligne de requête JSON, écrire une ligne de réponse JSON.",
  "已加载": "Chargé",
  "加载失败": "Échec du chargement",
  "启用": "Activer",
  "停用": "Désactiver",
  "来源": "Source",
  "没有可用来源": "Aucune source disponible",
  "标识要填字母、数字、下划线或短横线": "L'identifiant n'accepte que lettres, chiffres, souligné et tiret",
  "命令不能为空": "La commande est obligatoire",
  "每行一个参数，直接传给插件进程": "Un argument par ligne, transmis tel quel au processus du plugin",
  "全部": "Tout",
  "全局面板": "Tableau de bord",
  "运行时": "Runtime",
  "模型库": "Bibliothèque",
  "模型仓库": "Dépôt de modèles",
  "设置": "Réglages",
  "界面语言": "Langue de l’interface",
  "本地模型运行时": "Runtime de modèles local",
  "工作区": "Espace de travail",
  "本地模型": "Modèles locaux",
  "已加载实例": "Instances chargées",
  "并发上限": "Limite de concurrence",
  "各实例并行数之和": "Somme du parallélisme des instances",
  "空闲": "Libre",
  "运行中": "En cours",
  "未加载模型": "Aucun modèle chargé",
  "未找到 llama-server": "llama-server introuvable",
  "未配置": "Non configuré",
  "已就绪": "Prêt",
  "加载中…": "Chargement…",
  "卸载中": "Déchargement…",
  "重新加载": "Recharger",
  "重名": "Conflit de nom",
  "注意": "Remarque",
  "{n} 个版本": "{n} versions",
  "仅原始权重": "Poids bruts uniquement",
  "已显示 {a} 个模型 · 共 {b} 个仓库": "{a} modèles affichés · {b} dépôts au total",
  "共 {a} 个模型 · {b} 个仓库": "{a} modèles · {b} dépôts",
  "这个模型的其他版本": "Autres versions de ce modèle",
  "这是原始权重，USE 加载不了；这个模型的 GGUF 版本可以直接下载：": "Ce sont des poids bruts, que USE ne peut pas charger. Téléchargez plutôt une version GGUF de ce modèle :",
  "这是原始权重（safetensors），魔搭上没有找到同一模型的 GGUF 版本，USE 只能加载 GGUF。": "Ce sont des poids bruts (safetensors). Aucune version GGUF de ce modèle n'a été trouvée sur ModelScope ; USE ne charge que du GGUF.",
  "提示": "Astuce",
  "重要": "Important",
  "警告": "Avertissement",
  "小心": "Prudence",
  "内容不同": "contenu différent",
  "同名的另一个文件：": "Autre fichier du même nom : ",
  "异常退出": "Arrêt anormal",
  "已卸载": "Déchargé",
  "状态未知": "État inconnu",
  "与 USE 后端的连接断开，拿不到实例状态；恢复后会自动刷新。": "Connexion au backend USE perdue, l'état des instances est inconnu. La page se rafraîchit d'elle-même dès que le backend revient.",
  "后端无响应": "Backend sans réponse",
  "保存": "Enregistrer",
  "取消": "Annuler",
  "确定": "OK",
  "关闭": "Fermer",
  "删除": "Supprimer",
  "移除": "Retirer",
  "加载": "Charger",
  "停止": "Arrêter",
  "卸载": "Décharger",
  "全部卸载": "Tout décharger",
  "探测模型": "Détecter les modèles",
  "添加目录": "Ajouter un dossier",
  "重新检测全部": "Tout redétecter",
  "搜索": "Rechercher",
  "加载更多": "Charger plus",
  "保存下面的设置": "Enregistrer les réglages ci-dessous",
  "批量加载": "Charger la sélection",
  "批量卸载": "Décharger la sélection",
  "取消选择": "Annuler la sélection",
  "快速加载": "Chargement rapide",
  "清理已完成": "Nettoyer les terminés",
  "已复制": "Copié",
  "复制失败": "Échec de la copie",
  "状态": "État",
  "模型": "Modèle",
  "名称": "Nom",
  "架构": "Archi",
  "量化": "Quant",
  "大小": "Taille",
  "路径": "Chemin",
  "操作": "Actions",
  "版本": "Version",
  "端口": "Port",
  "上下文": "Contexte",
  "模型目录": "Dossiers de modèles",
  "运行时搜索目录": "Dossiers du runtime",
  "使用的运行时": "Runtime actif",
  "绑定地址": "Adresse d’écoute",
  "同时驻留的模型数上限": "Modèles chargés simultanément (max)",
  "加载超时（秒）": "Délai de chargement (s)",
  "配置文件": "Fichier de configuration",
  "模型上限": "Modèle max",
  "并行数": "Créneaux parallèles",
  "温度": "Température",
  "已连接": "Connecté",
  "连接中断": "Déconnecté",
  "连接中…": "Connexion…",
  "已加载": "Chargé",
  "未加载": "Non chargé",
  "加载中": "Chargement",
  "失败": "Échec",
  "完成": "Terminé",
  "等待中": "En attente",
  "正在下载": "Téléchargement",
  "已完成": "Terminé",
  "暂无数据": "Aucune donnée",
  "还没有加载任何模型": "Aucun modèle chargé pour l’instant",
  "没有可用的 llama-server": "Aucun llama-server utilisable",
  "请填写绑定地址，例如 127.0.0.1": "Indiquez une adresse d’écoute, par ex. 127.0.0.1",
  "端口需在 1..65535 之间": "Le port doit être entre 1 et 65535",
  "运行时配置已保存": "Réglages du runtime enregistrés",
  "模型目录已保存": "Dossiers de modèles enregistrés",
  "正在保存并探测…": "Enregistrement et détection…",
  "检索中…": "Recherche…",
  "请输入关键词": "Saisissez un mot-clé",
  "没有找到模型，换个关键词试试": "Rien trouvé, essayez un autre mot-clé",
  "搜索失败": "Échec de la recherche",
  "保存失败": "Échec de l’enregistrement",
  "保存成功": "Enregistré",
  "导出配置": "Exporter la configuration",
  "下载任务": "Téléchargements",
  "暂无下载任务": "Aucun téléchargement",
  "从模型社区检索并下载 GGUF": "Rechercher et télécharger des GGUF depuis ModelScope",
  "模型搜索目录": "Dossiers de modèles",
  "也可以直接指定运行时路径": "Vous pouvez aussi indiquer directement le runtime",
  "仅 GGUF": "GGUF uniquement",
  "从左侧选择一个模型查看详情": "Choisissez un modèle à gauche pour voir le détail",
  "例如 <运行时目录>": "ex. <运行时目录>",
  "例如 <模型目录>": "ex. <dossier de modèles>",
  "全选本页": "Tout sélectionner sur la page",
  "最近": "Récents",
  "受限仓库才需要，留空只用公开接口": "Nécessaire seulement pour les dépôts privés ; laisser vide pour l’API publique",
  "搜索模型…": "Rechercher sur ModelScope…",
  "已选 0": "0 sélectionné",
  "异常": "Anomalie",
  "扫描中…": "Analyse…",
  "按上下文": "Par contexte",
  "按最近使用": "Par usage récent",
  "按名称": "Par nom",
  "按名称 / 架构 / 量化 / 路径过滤": "Filtrer par nom / architecture / quantification / chemin",
  "按大小": "Par taille",
  "按量化": "Par quantification",
  "收藏": "Favori",
  "收藏置顶": "Favoris en tête",
  "从模型社区检索并下载到模型目录": "Depuis ModelScope, téléchargeable directement dans le dossier des modèles",
  "检索模型": "Rechercher des modèles",
  "模型详情": "Détail du modèle",
  "视觉": "Vision",
  "读取中…": "Lecture…",
  "输入关键词检索模型": "Rechercher des modèles sur ModelScope",
  "返回模型库": "Retour à la bibliothèque",
  "显存占用": "VRAM utilisée",
  "模型社区": "ModelScope",
  "服务信息": "Service",
  "构建时间": "Build",
  "运行时长": "Durée de service",
  "监听地址": "Écoute",
  "模型占用": "Stockage des modèles",
  "模型概览": "Vue de la bibliothèque",
  "视觉模型": "Modèles vision",
  "最近加载": "Utilisés récemment",
  "异常模型": "Modèles en erreur",
  "在线": "En ligne",
  "离线": "Hors ligne",
  "未知": "Inconnu",
  "显卡": "GPU",
  "没有探测到 NVIDIA 显卡": "Aucun GPU NVIDIA détecté",
  "个目录": "dossiers",
  "个模型": "modèles",
  "进行中": "en cours",
  "离线：连不上模型社区，检索和下载稍后再试。本地模型、加载与运行不受影响。": "Hors ligne : ModelScope injoignable, réessayez la recherche et le téléchargement plus tard. Les modèles locaux, le chargement et l’exécution ne sont pas affectés.",
  "并行数": "Créneaux parallèles",
  "配置导入 / 导出": "Import / export de configuration",
  "导入配置": "Importer la configuration",
  "配置结构": "schéma",
  "应用": "Appliquer",
  "正在应用…": "Application…",
  "导入成功": "Configuration importée",
  "将覆盖以下设置": "Ces réglages seront écrasés",
  "没有变化，配置一致": "Aucune différence — identique à l’actuelle",
  "文件不是合法 JSON": "Le fichier n’est pas un JSON valide",
  "读不了这个文件": "Impossible de lire ce fichier",
  "绑定地址 / 端口": "Adresse / port",
  "运行时路径": "Chemin du runtime",
  "运行时搜索目录": "Dossiers de recherche des runtimes",
  "加载超时": "Délai de chargement",
  "显存预留档位": "Réserve de VRAM",
  "无限制（0%）": "Illimité (0 %)",
  "宽松（10%）": "Souple (10 %)",
  "正常（35%）": "Normal (35 %)",
  "谨慎（40%）": "Prudent (40 %)",
  "严格（50%）": "Strict (50 %)",
  "OpenAI 入口": "Point d'accès OpenAI",
  "还没选定": "Non sélectionné",
  "高级：手动指定运行时路径": "Avancé : indiquer directement le runtime",
  "还没有添加运行时搜索目录": "Aucun dossier de recherche ajouté",
  "这里限制同时驻留几个模型。": "Cette valeur limite le nombre de modèles résidents simultanément.",
  "下载位置": "Dossier de téléchargement",
  "下载目录": "Dossier de téléchargement",
  "留空就用第一个模型目录": "Vide = premier dossier de modèles",
  "浏览…": "Parcourir…",
  "已保存下载位置": "Dossier de téléchargement enregistré",
  "删除文件": "Supprimer le fichier",
  "将删除 {f} 以及同目录下同名的分片文件，模型库里的这条记录随后也会消失。": "Supprime {f} et ses fragments dans le même dossier. L'entrée disparaît aussi de la bibliothèque.",
  "已删除 {n} 个文件": "{n} fichier(s) supprimé(s)",
  "已清理 {n} 条已完成任务": "{n} tâche(s) terminée(s) effacée(s)",
  "没有可清理的任务": "Rien à effacer",
  "打开目录选择器失败": "Impossible d'ouvrir le sélecteur de dossier",
};

const DE = {
  "已保存": "Gespeichert",
  "该标识已经存在": "Diese Kennung ist bereits vergeben",
  "编辑": "Bearbeiten",
  "还没有可用的模型社区，请到设置里添加插件": "Keine Modell-Community verfügbar. Fügen Sie in den Einstellungen ein Plugin hinzu.",
  "魔塔社区也是插件：删掉它模型库就没有来源了；想加回来，命令填 unionstudio-hub-modelscope.exe。": "ModelScope ist ebenfalls ein Plugin: Wird es entfernt, hat der Katalog keine Quelle. Zum Wiederhinzufügen als Befehl unionstudio-hub-modelscope.exe eintragen.",
  "留空表示不修改": "Leer lassen, um beizubehalten",
  "留空表示不需要": "Leer lassen, wenn nicht nötig",
  "确定删除这个插件？": "Dieses Plugin löschen?",
  "模型社区插件": "Plugins für Modell-Communities",
  "用外部程序接入其它模型社区，保存后立即出现在仓库页的来源里": "Andere Communities per externem Programm anbinden; die Quelle erscheint sofort nach dem Speichern",
  "还没有接入插件": "Noch keine Plugins",
  "标识": "Kennung",
  "显示名": "Anzeigename",
  "参数（每行一个）": "Argumente (eins pro Zeile)",
  "令牌": "Token",
  "超时（秒）": "Timeout (s)",
  "添加插件": "Plugin hinzufügen",
  "插件协议见 docs/hub-plugins.md：读一行 JSON 请求，写一行 JSON 响应。": "Protokoll: siehe docs/hub-plugins.md — eine JSON-Anfragezeile lesen, eine JSON-Antwortzeile schreiben.",
  "已加载": "Geladen",
  "加载失败": "Laden fehlgeschlagen",
  "启用": "Aktivieren",
  "停用": "Deaktivieren",
  "来源": "Quelle",
  "没有可用来源": "Keine Quelle verfügbar",
  "标识要填字母、数字、下划线或短横线": "Die Kennung darf nur Buchstaben, Ziffern, Unterstrich und Bindestrich enthalten",
  "命令不能为空": "Befehl darf nicht leer sein",
  "每行一个参数，直接传给插件进程": "Ein Argument pro Zeile, direkt an den Plugin-Prozess",
  "全部": "Alle",
  "全局面板": "Übersicht",
  "运行时": "Runtime",
  "模型库": "Modellbibliothek",
  "模型仓库": "Modellarchiv",
  "设置": "Einstellungen",
  "界面语言": "Oberflächensprache",
  "本地模型运行时": "Lokale Modell-Laufzeit",
  "工作区": "Arbeitsbereich",
  "本地模型": "Lokale Modelle",
  "已加载实例": "Geladene Instanzen",
  "并发上限": "Parallelitätslimit",
  "各实例并行数之和": "Summe der Parallelität aller Instanzen",
  "空闲": "Leer",
  "运行中": "Läuft",
  "未加载模型": "Kein Modell geladen",
  "未找到 llama-server": "llama-server nicht gefunden",
  "未配置": "Nicht konfiguriert",
  "已就绪": "Bereit",
  "加载中…": "Wird geladen…",
  "卸载中": "Wird entladen…",
  "重新加载": "Neu laden",
  "重名": "Namenskonflikt",
  "注意": "Hinweis",
  "{n} 个版本": "{n} Versionen",
  "仅原始权重": "Nur Rohgewichte",
  "已显示 {a} 个模型 · 共 {b} 个仓库": "{a} Modelle angezeigt · {b} Repos insgesamt",
  "共 {a} 个模型 · {b} 个仓库": "{a} Modelle · {b} Repos",
  "这个模型的其他版本": "Andere Versionen dieses Modells",
  "这是原始权重，USE 加载不了；这个模型的 GGUF 版本可以直接下载：": "Das sind Rohgewichte, die USE nicht laden kann. Laden Sie stattdessen eine GGUF-Version dieses Modells herunter:",
  "这是原始权重（safetensors），魔搭上没有找到同一模型的 GGUF 版本，USE 只能加载 GGUF。": "Das sind Rohgewichte (safetensors). Auf ModelScope wurde keine GGUF-Version dieses Modells gefunden; USE lädt nur GGUF.",
  "提示": "Tipp",
  "重要": "Wichtig",
  "警告": "Warnung",
  "小心": "Vorsicht",
  "内容不同": "anderer Inhalt",
  "同名的另一个文件：": "Andere Datei mit gleichem Namen: ",
  "异常退出": "Abgestürzt",
  "已卸载": "Entladen",
  "状态未知": "Status unbekannt",
  "与 USE 后端的连接断开，拿不到实例状态；恢复后会自动刷新。": "Verbindung zum USE-Backend verloren, Instanzstatus unbekannt. Sobald das Backend wieder da ist, aktualisiert es sich von selbst.",
  "后端无响应": "Backend antwortet nicht",
  "保存": "Speichern",
  "取消": "Abbrechen",
  "确定": "OK",
  "关闭": "Schließen",
  "删除": "Löschen",
  "移除": "Entfernen",
  "加载": "Laden",
  "停止": "Stoppen",
  "卸载": "Entladen",
  "全部卸载": "Alle entladen",
  "探测模型": "Modelle suchen",
  "添加目录": "Ordner hinzufügen",
  "重新检测全部": "Alles neu suchen",
  "搜索": "Suchen",
  "加载更多": "Mehr laden",
  "保存下面的设置": "Einstellungen unten speichern",
  "批量加载": "Auswahl laden",
  "批量卸载": "Auswahl entladen",
  "取消选择": "Auswahl aufheben",
  "快速加载": "Schnell laden",
  "清理已完成": "Abgeschlossene löschen",
  "已复制": "Kopiert",
  "复制失败": "Kopieren fehlgeschlagen",
  "状态": "Status",
  "模型": "Modell",
  "名称": "Name",
  "架构": "Architektur",
  "量化": "Quantisierung",
  "大小": "Größe",
  "路径": "Pfad",
  "操作": "Aktionen",
  "版本": "Version",
  "端口": "Port",
  "上下文": "Kontext",
  "模型目录": "Modellordner",
  "运行时搜索目录": "Laufzeit-Suchordner",
  "使用的运行时": "Aktive Laufzeit",
  "绑定地址": "Bindeadresse",
  "同时驻留的模型数上限": "Max. gleichzeitig geladene Modelle",
  "加载超时（秒）": "Lade-Timeout (s)",
  "配置文件": "Konfigurationsdatei",
  "模型上限": "Modelllimit",
  "并行数": "Parallele Slots",
  "温度": "Temperatur",
  "已连接": "Verbunden",
  "连接中断": "Verbindung getrennt",
  "连接中…": "Verbinden…",
  "已加载": "Geladen",
  "未加载": "Nicht geladen",
  "加载中": "Wird geladen",
  "失败": "Fehler",
  "完成": "Fertig",
  "等待中": "Wartet",
  "正在下载": "Wird heruntergeladen",
  "已完成": "Abgeschlossen",
  "暂无数据": "Keine Daten",
  "还没有加载任何模型": "Noch keine Modelle geladen",
  "没有可用的 llama-server": "Kein nutzbarer llama-server",
  "请填写绑定地址，例如 127.0.0.1": "Bindeadresse angeben, z. B. 127.0.0.1",
  "端口需在 1..65535 之间": "Port muss zwischen 1 und 65535 liegen",
  "运行时配置已保存": "Laufzeiteinstellungen gespeichert",
  "模型目录已保存": "Modellordner gespeichert",
  "正在保存并探测…": "Speichern und suchen…",
  "检索中…": "Suche…",
  "请输入关键词": "Suchbegriff eingeben",
  "没有找到模型，换个关键词试试": "Nichts gefunden — anderer Begriff?",
  "搜索失败": "Suche fehlgeschlagen",
  "保存失败": "Speichern fehlgeschlagen",
  "保存成功": "Gespeichert",
  "导出配置": "Konfiguration exportieren",
  "下载任务": "Downloads",
  "暂无下载任务": "Keine Downloads",
  "从模型社区检索并下载 GGUF": "GGUF auf ModelScope suchen und laden",
  "模型搜索目录": "Modell-Suchordner",
  "也可以直接指定运行时路径": "Alternativ den Pfad zur Laufzeit direkt angeben",
  "仅 GGUF": "Nur GGUF",
  "从左侧选择一个模型查看详情": "Modell links auswählen für Details",
  "例如 <运行时目录>": "z. B. <运行时目录>",
  "例如 <模型目录>": "z. B. <Modellordner>",
  "全选本页": "Alle auf dieser Seite",
  "最近": "Zuletzt",
  "受限仓库才需要，留空只用公开接口": "Nur für eingeschränkte Repos nötig, leer lassen für öffentliche API",
  "搜索模型…": "Auf ModelScope suchen…",
  "已选 0": "0 ausgewählt",
  "异常": "Fehler",
  "扫描中…": "Scannen…",
  "按上下文": "Nach Kontext",
  "按最近使用": "Nach letzter Nutzung",
  "按名称": "Nach Name",
  "按名称 / 架构 / 量化 / 路径过滤": "Nach Name / Architektur / Quantisierung / Pfad filtern",
  "按大小": "Nach Größe",
  "按量化": "Nach Quantisierung",
  "收藏": "Favorit",
  "收藏置顶": "Favoriten zuerst",
  "从模型社区检索并下载到模型目录": "Von ModelScope, direkt in den Modellordner ladbar",
  "检索模型": "Modelle suchen",
  "模型详情": "Modelldetails",
  "视觉": "Vision",
  "读取中…": "Wird gelesen…",
  "输入关键词检索模型": "ModelScope nach Modellen durchsuchen",
  "返回模型库": "Zurück zur Bibliothek",
  "显存占用": "VRAM belegt",
  "模型社区": "ModelScope",
  "服务信息": "Dienst",
  "构建时间": "Build",
  "运行时长": "Laufzeit",
  "监听地址": "Lauscht auf",
  "模型占用": "Modellspeicher",
  "模型概览": "Bibliothek im Überblick",
  "视觉模型": "Vision-Modelle",
  "最近加载": "Zuletzt genutzt",
  "异常模型": "Fehlerhafte Modelle",
  "在线": "Online",
  "离线": "Offline",
  "未知": "Unbekannt",
  "显卡": "GPU",
  "没有探测到 NVIDIA 显卡": "Keine NVIDIA-GPU gefunden",
  "个目录": "Ordner",
  "个模型": "Modelle",
  "进行中": "läuft",
  "离线：连不上模型社区，检索和下载稍后再试。本地模型、加载与运行不受影响。": "Offline: ModelScope nicht erreichbar, Suche und Download später erneut versuchen. Lokale Modelle, Laden und Ausführen sind nicht betroffen.",
  "并行数": "Parallele Slots",
  "配置导入 / 导出": "Konfiguration importieren / exportieren",
  "导入配置": "Konfiguration importieren",
  "配置结构": "Schema",
  "应用": "Übernehmen",
  "正在应用…": "Wird übernommen…",
  "导入成功": "Konfiguration importiert",
  "将覆盖以下设置": "Diese Einstellungen werden überschrieben",
  "没有变化，配置一致": "Keine Unterschiede — identisch mit aktuell",
  "文件不是合法 JSON": "Datei ist kein gültiges JSON",
  "读不了这个文件": "Datei konnte nicht gelesen werden",
  "绑定地址 / 端口": "Adresse / Port",
  "运行时路径": "Runtime-Pfad",
  "运行时搜索目录": "Runtime-Suchordner",
  "加载超时": "Lade-Timeout",
  "显存预留档位": "VRAM-Reserve",
  "无限制（0%）": "Unbegrenzt (0 %)",
  "宽松（10%）": "Locker (10 %)",
  "正常（35%）": "Normal (35 %)",
  "谨慎（40%）": "Vorsichtig (40 %)",
  "严格（50%）": "Streng (50 %)",
  "OpenAI 入口": "OpenAI-Endpunkt",
  "高级：手动指定运行时路径": "Erweitert: Laufzeit direkt angeben",
  "还没有添加运行时搜索目录": "Noch kein Suchordner hinzugefügt",
  "还没选定": "Nicht ausgewählt",
  "这里限制同时驻留几个模型。": "Hier wird begrenzt, wie viele Modelle gleichzeitig resident bleiben.",
  "下载位置": "Download-Ordner",
  "下载目录": "Download-Ordner",
  "留空就用第一个模型目录": "Leer = erster Modellordner",
  "浏览…": "Durchsuchen…",
  "已保存下载位置": "Download-Ordner gespeichert",
  "删除文件": "Datei löschen",
  "将删除 {f} 以及同目录下同名的分片文件，模型库里的这条记录随后也会消失。": "Löscht {f} und dessen Teildateien im selben Ordner. Der Eintrag verschwindet auch aus der Modellbibliothek.",
  "已删除 {n} 个文件": "{n} Datei(en) gelöscht",
  "已清理 {n} 条已完成任务": "{n} abgeschlossene Aufgabe(n) entfernt",
  "没有可清理的任务": "Nichts zu entfernen",
  "打开目录选择器失败": "Ordnerauswahl konnte nicht geöffnet werden",
};

const JA = {
  "已保存": "保存しました",
  "该标识已经存在": "この識別子は既に使われています",
  "编辑": "編集",
  "还没有可用的模型社区，请到设置里添加插件": "利用できるモデルコミュニティがありません。設定でプラグインを追加してください。",
  "魔塔社区也是插件：删掉它模型库就没有来源了；想加回来，命令填 unionstudio-hub-modelscope.exe。": "ModelScope もプラグインです。削除すると一覧の取得元がなくなります。元に戻すにはコマンドに unionstudio-hub-modelscope.exe を指定してください。",
  "留空表示不修改": "空欄なら変更しません",
  "留空表示不需要": "不要なら空欄",
  "确定删除这个插件？": "このプラグインを削除しますか？",
  "模型社区插件": "モデルコミュニティプラグイン",
  "用外部程序接入其它模型社区，保存后立即出现在仓库页的来源里": "外部プログラムで他のモデルコミュニティを接続します。保存するとリポジトリページのソースに表示されます",
  "还没有接入插件": "接続済みのプラグインはありません",
  "标识": "識別子",
  "显示名": "表示名",
  "参数（每行一个）": "引数（1行に1つ）",
  "令牌": "トークン",
  "超时（秒）": "タイムアウト（秒）",
  "添加插件": "プラグインを追加",
  "插件协议见 docs/hub-plugins.md：读一行 JSON 请求，写一行 JSON 响应。": "プロトコルは docs/hub-plugins.md を参照：JSON リクエストを1行読み、JSON レスポンスを1行書きます。",
  "已加载": "読み込み済み",
  "加载失败": "読み込み失敗",
  "启用": "有効化",
  "停用": "無効化",
  "来源": "ソース",
  "没有可用来源": "利用できるソースがありません",
  "标识要填字母、数字、下划线或短横线": "識別子は英数字・アンダースコア・ハイフンのみ使用できます",
  "命令不能为空": "コマンドを入力してください",
  "每行一个参数，直接传给插件进程": "1行に1つの引数。そのままプラグインプロセスに渡されます",
  "全部": "すべて",
  "全局面板": "ダッシュボード",
  "运行时": "ランタイム",
  "模型库": "モデルライブラリ",
  "模型仓库": "モデルリポジトリ",
  "设置": "設定",
  "界面语言": "表示言語",
  "本地模型运行时": "ローカルモデルランタイム",
  "工作区": "ワークスペース",
  "本地模型": "ローカルモデル",
  "已加载实例": "読み込み済みインスタンス",
  "并发上限": "並列上限",
  "各实例并行数之和": "各インスタンスの並列数の合計",
  "空闲": "空き",
  "运行中": "実行中",
  "未加载模型": "モデル未読み込み",
  "未找到 llama-server": "llama-server が見つかりません",
  "未配置": "未設定",
  "已就绪": "準備完了",
  "加载中…": "読み込み中…",
  "卸载中": "解放中…",
  "重新加载": "再読み込み",
  "重名": "名前が重複",
  "注意": "注記",
  "{n} 个版本": "{n} バージョン",
  "仅原始权重": "元の重みのみ",
  "已显示 {a} 个模型 · 共 {b} 个仓库": "{a} モデルを表示 · 全 {b} リポジトリ",
  "共 {a} 个模型 · {b} 个仓库": "{a} モデル · {b} リポジトリ",
  "这个模型的其他版本": "このモデルの他のバージョン",
  "这是原始权重，USE 加载不了；这个模型的 GGUF 版本可以直接下载：": "これは元の重みで USE では読み込めません。このモデルの GGUF 版をダウンロードしてください：",
  "这是原始权重（safetensors），魔搭上没有找到同一模型的 GGUF 版本，USE 只能加载 GGUF。": "これは元の重み（safetensors）です。同じモデルの GGUF 版が魔搭で見つかりませんでした。USE は GGUF のみ読み込めます。",
  "提示": "ヒント",
  "重要": "重要",
  "警告": "警告",
  "小心": "注意",
  "内容不同": "内容が異なる",
  "同名的另一个文件：": "同名の別ファイル：",
  "异常退出": "異常終了",
  "已卸载": "解放済み",
  "状态未知": "状態不明",
  "与 USE 后端的连接断开，拿不到实例状态；恢复后会自动刷新。": "USE バックエンドへの接続が切れたため、インスタンスの状態は不明です。復旧すると自動で再取得します。",
  "后端无响应": "バックエンドが応答しません",
  "保存": "保存",
  "取消": "キャンセル",
  "确定": "OK",
  "关闭": "閉じる",
  "删除": "削除",
  "移除": "除外",
  "加载": "読み込む",
  "停止": "停止",
  "卸载": "解放",
  "全部卸载": "すべて解放",
  "探测模型": "モデルを検出",
  "添加目录": "フォルダーを追加",
  "重新检测全部": "すべて再検出",
  "搜索": "検索",
  "加载更多": "さらに読み込む",
  "保存下面的设置": "下の設定を保存",
  "批量加载": "選択を読み込む",
  "批量卸载": "選択を解放",
  "取消选择": "選択を解除",
  "快速加载": "クイック読み込み",
  "清理已完成": "完了分を削除",
  "已复制": "コピーしました",
  "复制失败": "コピーに失敗",
  "状态": "状態",
  "模型": "モデル",
  "名称": "名前",
  "架构": "アーキテクチャ",
  "量化": "量子化",
  "大小": "サイズ",
  "路径": "パス",
  "操作": "操作",
  "版本": "バージョン",
  "端口": "ポート",
  "上下文": "コンテキスト",
  "模型目录": "モデルフォルダー",
  "运行时搜索目录": "ランタイム検索フォルダー",
  "使用的运行时": "使用中のランタイム",
  "绑定地址": "バインドアドレス",
  "同时驻留的模型数上限": "同時に常駐できるモデル数",
  "加载超时（秒）": "読み込みタイムアウト（秒）",
  "配置文件": "構成ファイル",
  "模型上限": "モデル上限",
  "并行数": "並列スロット",
  "温度": "温度",
  "已连接": "接続済み",
  "连接中断": "接続が切れました",
  "连接中…": "接続中…",
  "已加载": "読み込み済み",
  "未加载": "未読み込み",
  "加载中": "読み込み中",
  "失败": "失敗",
  "完成": "完了",
  "等待中": "待機中",
  "正在下载": "ダウンロード中",
  "已完成": "完了",
  "暂无数据": "データなし",
  "还没有加载任何模型": "まだモデルを読み込んでいません",
  "没有可用的 llama-server": "使用できる llama-server がありません",
  "请填写绑定地址，例如 127.0.0.1": "バインドアドレスを入力してください（例 127.0.0.1）",
  "端口需在 1..65535 之间": "ポートは 1〜65535 の範囲で指定してください",
  "运行时配置已保存": "ランタイム設定を保存しました",
  "模型目录已保存": "モデルフォルダーを保存しました",
  "正在保存并探测…": "保存して検出中…",
  "检索中…": "検索中…",
  "请输入关键词": "キーワードを入力してください",
  "没有找到模型，换个关键词试试": "見つかりません。別のキーワードをお試しください",
  "搜索失败": "検索に失敗",
  "保存失败": "保存に失敗",
  "保存成功": "保存しました",
  "导出配置": "構成をエクスポート",
  "下载任务": "ダウンロード",
  "暂无下载任务": "ダウンロードはありません",
  "从模型社区检索并下载 GGUF": "ModelScope で GGUF を検索してダウンロード",
  "模型搜索目录": "モデル検索フォルダー",
  "也可以直接指定运行时路径": "ランタイムのパスを直接指定することもできます",
  "仅 GGUF": "GGUF のみ",
  "从左侧选择一个模型查看详情": "左の一覧からモデルを選ぶと詳細が表示されます",
  "例如 <运行时目录>": "例 <运行时目录>",
  "例如 <模型目录>": "例 <モデルフォルダー>",
  "全选本页": "このページを全選択",
  "最近": "最近",
  "受限仓库才需要，留空只用公开接口": "限定リポジトリのみ必要。空欄なら公開 API のみ使用",
  "搜索模型…": "ModelScope で検索…",
  "已选 0": "0 件選択",
  "异常": "異常",
  "扫描中…": "スキャン中…",
  "按上下文": "コンテキスト順",
  "按最近使用": "最近使った順",
  "按名称": "名前順",
  "按名称 / 架构 / 量化 / 路径过滤": "名前 / アーキテクチャ / 量子化 / パスで絞り込む",
  "按大小": "サイズ順",
  "按量化": "量子化順",
  "收藏": "お気に入り",
  "收藏置顶": "お気に入りを先頭に",
  "从模型社区检索并下载到模型目录": "ModelScope 由来、モデルフォルダーへ直接ダウンロード可能",
  "检索模型": "モデルを検索",
  "模型详情": "モデル詳細",
  "视觉": "ビジョン",
  "读取中…": "読み込み中…",
  "输入关键词检索模型": "キーワードで ModelScope のモデルを検索",
  "返回模型库": "ライブラリに戻る",
  "显存占用": "VRAM 使用率",
  "模型社区": "ModelScope",
  "服务信息": "サービス",
  "构建时间": "ビルド日時",
  "运行时长": "稼働時間",
  "监听地址": "待受アドレス",
  "模型占用": "モデル容量",
  "模型概览": "ライブラリ概況",
  "视觉模型": "ビジョンモデル",
  "最近加载": "最近使ったモデル",
  "异常模型": "異常なモデル",
  "在线": "オンライン",
  "离线": "オフライン",
  "未知": "不明",
  "显卡": "GPU",
  "没有探测到 NVIDIA 显卡": "NVIDIA GPU が見つかりません",
  "个目录": "フォルダー",
  "个模型": "モデル",
  "进行中": "実行中",
  "离线：连不上模型社区，检索和下载稍后再试。本地模型、加载与运行不受影响。": "オフライン：ModelScope に接続できません。検索とダウンロードは後で再試行してください。ローカルモデルの読み込みと実行は影響を受けません。",
  "并行数": "並列スロット",
  "配置导入 / 导出": "構成のインポート / エクスポート",
  "导入配置": "構成をインポート",
  "配置结构": "スキーマ",
  "应用": "適用",
  "正在应用…": "適用中…",
  "导入成功": "構成をインポートしました",
  "将覆盖以下设置": "次の設定を上書きします",
  "没有变化，配置一致": "差分なし — 現在と同じです",
  "文件不是合法 JSON": "ファイルが正しい JSON ではありません",
  "读不了这个文件": "ファイルを読み込めません",
  "绑定地址 / 端口": "バインド先 / ポート",
  "运行时路径": "ランタイムのパス",
  "运行时搜索目录": "ランタイム検索フォルダー",
  "加载超时": "読み込みタイムアウト",
  "显存预留档位": "VRAM 予約",
  "无限制（0%）": "無制限（0%）",
  "宽松（10%）": "ゆるめ（10%）",
  "正常（35%）": "標準（35%）",
  "谨慎（40%）": "慎重（40%）",
  "严格（50%）": "厳格（50%）",
  "高级：手动指定运行时路径": "詳細: ランタイムのパスを直接指定",
  "OpenAI 入口": "OpenAI エンドポイント",
  "还没有添加运行时搜索目录": "検索フォルダがまだ追加されていません",
  "这里限制同时驻留几个模型。": "同時に常駐できるモデル数を制限します。",
  "还没选定": "未選択",
  "下载位置": "ダウンロード先",
  "下载目录": "ダウンロード先フォルダー",
  "留空就用第一个模型目录": "空欄なら最初のモデルフォルダー",
  "浏览…": "参照…",
  "已保存下载位置": "ダウンロード先を保存しました",
  "删除文件": "ファイルを削除",
  "将删除 {f} 以及同目录下同名的分片文件，模型库里的这条记录随后也会消失。": "{f} と同じフォルダー内の分割ファイルを削除します。モデルライブラリの項目も消えます。",
  "已删除 {n} 个文件": "{n} 個のファイルを削除しました",
  "已清理 {n} 条已完成任务": "完了したタスクを {n} 件消しました",
  "没有可清理的任务": "消すタスクはありません",
  "打开目录选择器失败": "フォルダー選択を開けませんでした",
};

const KO = {
  "已保存": "저장했습니다",
  "该标识已经存在": "이미 사용 중인 식별자입니다",
  "编辑": "편집",
  "还没有可用的模型社区，请到设置里添加插件": "사용할 수 있는 모델 커뮤니티가 없습니다. 설정에서 플러그인을 추가하세요.",
  "魔塔社区也是插件：删掉它模型库就没有来源了；想加回来，命令填 unionstudio-hub-modelscope.exe。": "ModelScope도 플러그인입니다. 삭제하면 모델 목록의 출처가 없어집니다. 다시 추가하려면 명령에 unionstudio-hub-modelscope.exe를 입력하세요.",
  "留空表示不修改": "비워 두면 변경하지 않습니다",
  "留空表示不需要": "필요 없으면 비워 두세요",
  "确定删除这个插件？": "이 플러그인을 삭제할까요?",
  "模型社区插件": "모델 커뮤니티 플러그인",
  "用外部程序接入其它模型社区，保存后立即出现在仓库页的来源里": "외부 프로그램으로 다른 모델 커뮤니티를 연결합니다. 저장하면 저장소 페이지의 소스에 바로 나타납니다",
  "还没有接入插件": "연결된 플러그인이 없습니다",
  "标识": "식별자",
  "显示名": "표시 이름",
  "参数（每行一个）": "인수(한 줄에 하나)",
  "令牌": "토큰",
  "超时（秒）": "제한 시간(초)",
  "添加插件": "플러그인 추가",
  "插件协议见 docs/hub-plugins.md：读一行 JSON 请求，写一行 JSON 响应。": "프로토콜은 docs/hub-plugins.md 참고: JSON 요청 한 줄을 읽고 JSON 응답 한 줄을 씁니다.",
  "已加载": "불러옴",
  "加载失败": "불러오기 실패",
  "启用": "사용",
  "停用": "중지",
  "来源": "소스",
  "没有可用来源": "사용 가능한 소스가 없습니다",
  "标识要填字母、数字、下划线或短横线": "식별자는 영문, 숫자, 밑줄, 하이픈만 사용할 수 있습니다",
  "命令不能为空": "명령을 입력하세요",
  "每行一个参数，直接传给插件进程": "한 줄에 인수 하나, 그대로 플러그인 프로세스에 전달됩니다",
  "全部": "전체",
  "全局面板": "대시보드",
  "运行时": "런타임",
  "模型库": "모델 라이브러리",
  "模型仓库": "모델 저장소",
  "设置": "설정",
  "界面语言": "인터페이스 언어",
  "本地模型运行时": "로컬 모델 런타임",
  "工作区": "작업 공간",
  "本地模型": "로컬 모델",
  "已加载实例": "로드된 인스턴스",
  "并发上限": "동시성 한도",
  "各实例并行数之和": "인스턴스별 병렬 수 합계",
  "空闲": "유휴",
  "运行中": "실행 중",
  "未加载模型": "모델 미로드",
  "未找到 llama-server": "llama-server를 찾을 수 없음",
  "未配置": "미설정",
  "已就绪": "준비됨",
  "加载中…": "로드 중…",
  "卸载中": "해제 중…",
  "重新加载": "다시 로드",
  "重名": "이름 중복",
  "注意": "참고",
  "{n} 个版本": "{n}개 버전",
  "仅原始权重": "원본 가중치만",
  "已显示 {a} 个模型 · 共 {b} 个仓库": "{a}개 모델 표시 · 전체 {b}개 저장소",
  "共 {a} 个模型 · {b} 个仓库": "{a}개 모델 · {b}개 저장소",
  "这个模型的其他版本": "이 모델의 다른 버전",
  "这是原始权重，USE 加载不了；这个模型的 GGUF 版本可以直接下载：": "원본 가중치라 USE에서 불러올 수 없습니다. 이 모델의 GGUF 버전을 내려받으세요:",
  "这是原始权重（safetensors），魔搭上没有找到同一模型的 GGUF 版本，USE 只能加载 GGUF。": "원본 가중치(safetensors)입니다. 같은 모델의 GGUF 버전을 찾지 못했습니다. USE는 GGUF만 불러올 수 있습니다.",
  "提示": "팁",
  "重要": "중요",
  "警告": "경고",
  "小心": "주의",
  "内容不同": "내용 다름",
  "同名的另一个文件：": "같은 이름의 다른 파일: ",
  "异常退出": "비정상 종료",
  "已卸载": "해제됨",
  "状态未知": "상태 알 수 없음",
  "与 USE 后端的连接断开，拿不到实例状态；恢复后会自动刷新。": "USE 백엔드 연결이 끊겨 인스턴스 상태를 알 수 없습니다. 복구되면 자동으로 새로 고칩니다.",
  "后端无响应": "백엔드 응답 없음",
  "保存": "저장",
  "取消": "취소",
  "确定": "확인",
  "关闭": "닫기",
  "删除": "삭제",
  "移除": "제외",
  "加载": "로드",
  "停止": "중지",
  "卸载": "해제",
  "全部卸载": "모두 해제",
  "探测模型": "모델 찾기",
  "添加目录": "폴더 추가",
  "重新检测全部": "전체 다시 찾기",
  "搜索": "검색",
  "加载更多": "더 보기",
  "保存下面的设置": "아래 설정 저장",
  "批量加载": "선택 항목 로드",
  "批量卸载": "선택 항목 해제",
  "取消选择": "선택 해제",
  "快速加载": "빠른 로드",
  "清理已完成": "완료된 항목 정리",
  "已复制": "복사됨",
  "复制失败": "복사 실패",
  "状态": "상태",
  "模型": "모델",
  "名称": "이름",
  "架构": "아키텍처",
  "量化": "양자화",
  "大小": "크기",
  "路径": "경로",
  "操作": "작업",
  "版本": "버전",
  "端口": "포트",
  "上下文": "컨텍스트",
  "模型目录": "모델 폴더",
  "运行时搜索目录": "런타임 검색 폴더",
  "使用的运行时": "사용 중인 런타임",
  "绑定地址": "바인드 주소",
  "同时驻留的模型数上限": "동시에 상주할 모델 수",
  "加载超时（秒）": "로드 제한 시간(초)",
  "配置文件": "구성 파일",
  "模型上限": "모델 한도",
  "并行数": "병렬 슬롯",
  "温度": "온도",
  "已连接": "연결됨",
  "连接中断": "연결 끊김",
  "连接中…": "연결 중…",
  "已加载": "로드됨",
  "未加载": "로드 안 됨",
  "加载中": "로드 중",
  "失败": "실패",
  "完成": "완료",
  "等待中": "대기 중",
  "正在下载": "다운로드 중",
  "已完成": "완료됨",
  "暂无数据": "데이터 없음",
  "还没有加载任何模型": "아직 모델을 로드하지 않았습니다",
  "没有可用的 llama-server": "사용할 수 있는 llama-server 없음",
  "请填写绑定地址，例如 127.0.0.1": "바인드 주소를 입력하세요(예: 127.0.0.1)",
  "端口需在 1..65535 之间": "포트는 1~65535 범위여야 합니다",
  "运行时配置已保存": "런타임 설정 저장됨",
  "模型目录已保存": "모델 폴더 저장됨",
  "正在保存并探测…": "저장하고 찾는 중…",
  "检索中…": "검색 중…",
  "请输入关键词": "키워드를 입력하세요",
  "没有找到模型，换个关键词试试": "찾지 못했습니다. 다른 키워드를 시도하세요",
  "搜索失败": "검색 실패",
  "保存失败": "저장 실패",
  "保存成功": "저장됨",
  "导出配置": "구성 내보내기",
  "下载任务": "다운로드",
  "暂无下载任务": "다운로드 작업 없음",
  "从模型社区检索并下载 GGUF": "ModelScope에서 GGUF 검색 및 다운로드",
  "模型搜索目录": "모델 검색 폴더",
  "也可以直接指定运行时路径": "런타임 경로를 직접 지정할 수도 있습니다",
  "仅 GGUF": "GGUF만",
  "从左侧选择一个模型查看详情": "왼쪽에서 모델을 선택하면 상세 정보가 표시됩니다",
  "例如 <运行时目录>": "예: <运行时目录>",
  "例如 <模型目录>": "예: <모델 폴더>",
  "全选本页": "이 페이지 전체 선택",
  "最近": "최근",
  "受限仓库才需要，留空只用公开接口": "제한 저장소에만 필요하며, 비우면 공개 API만 사용",
  "搜索模型…": "ModelScope에서 검색…",
  "已选 0": "0개 선택",
  "异常": "이상",
  "扫描中…": "검사 중…",
  "按上下文": "컨텍스트순",
  "按最近使用": "최근 사용순",
  "按名称": "이름순",
  "按名称 / 架构 / 量化 / 路径过滤": "이름 / 아키텍처 / 양자화 / 경로로 필터",
  "按大小": "크기순",
  "按量化": "양자화순",
  "收藏": "즐겨찾기",
  "收藏置顶": "즐겨찾기 우선",
  "从模型社区检索并下载到模型目录": "ModelScope 제공, 모델 폴더로 바로 다운로드 가능",
  "检索模型": "모델 검색",
  "模型详情": "모델 상세",
  "视觉": "비전",
  "读取中…": "읽는 중…",
  "输入关键词检索模型": "키워드로 ModelScope 모델 검색",
  "返回模型库": "라이브러리로 돌아가기",
  "显存占用": "VRAM 사용률",
  "模型社区": "ModelScope",
  "服务信息": "서비스",
  "构建时间": "빌드 시각",
  "运行时长": "가동 시간",
  "监听地址": "수신 주소",
  "模型占用": "모델 용량",
  "模型概览": "라이브러리 개요",
  "视觉模型": "비전 모델",
  "最近加载": "최근 사용",
  "异常模型": "이상 모델",
  "在线": "온라인",
  "离线": "오프라인",
  "未知": "알 수 없음",
  "显卡": "GPU",
  "没有探测到 NVIDIA 显卡": "NVIDIA GPU를 찾지 못했습니다",
  "个目录": "폴더",
  "个模型": "모델",
  "进行中": "진행 중",
  "离线：连不上模型社区，检索和下载稍后再试。本地模型、加载与运行不受影响。": "오프라인: ModelScope에 연결할 수 없습니다. 검색과 다운로드를 나중에 다시 시도하세요. 로컬 모델 로드와 실행은 영향받지 않습니다.",
  "并行数": "병렬 슬롯",
  "配置导入 / 导出": "구성 가져오기 / 내보내기",
  "导入配置": "구성 가져오기",
  "配置结构": "스키마",
  "应用": "적용",
  "正在应用…": "적용 중…",
  "导入成功": "구성을 가져왔습니다",
  "将覆盖以下设置": "다음 설정을 덮어씁니다",
  "没有变化，配置一致": "차이 없음 — 현재와 동일",
  "文件不是合法 JSON": "파일이 올바른 JSON이 아닙니다",
  "读不了这个文件": "파일을 읽을 수 없습니다",
  "绑定地址 / 端口": "바인드 주소 / 포트",
  "运行时路径": "런타임 경로",
  "运行时搜索目录": "런타임 검색 폴더",
  "加载超时": "로드 시간 초과",
  "显存预留档位": "VRAM 예약",
  "无限制（0%）": "무제한(0%)",
  "宽松（10%）": "완화(10%)",
  "高级：手动指定运行时路径": "고급: 런타임 경로 직접 지정",
  "正常（35%）": "보통(35%)",
  "谨慎（40%）": "신중(40%)",
  "严格（50%）": "엄격(50%)",
  "还没有添加运行时搜索目录": "아직 추가된 검색 폴더가 없습니다",
  "OpenAI 入口": "OpenAI 엔드포인트",
  "这里限制同时驻留几个模型。": "동시에 상주할 수 있는 모델 수를 제한합니다.",
  "还没选定": "미선택",
  "下载位置": "다운로드 위치",
  "下载目录": "다운로드 폴더",
  "留空就用第一个模型目录": "비워 두면 첫 번째 모델 폴더 사용",
  "浏览…": "찾아보기…",
  "已保存下载位置": "다운로드 위치를 저장했습니다",
  "删除文件": "파일 삭제",
  "将删除 {f} 以及同目录下同名的分片文件，模型库里的这条记录随后也会消失。": "{f} 및 같은 폴더의 분할 파일을 삭제합니다. 모델 라이브러리의 항목도 사라집니다.",
  "已删除 {n} 个文件": "파일 {n}개를 삭제했습니다",
  "已清理 {n} 条已完成任务": "완료된 작업 {n}개를 정리했습니다",
  "没有可清理的任务": "정리할 작업이 없습니다",
  "打开目录选择器失败": "폴더 선택기를 열지 못했습니다",
};

// 支持的语言。中文零成本（key 就是中文原文），其余查表，
// 表里缺的串先回退英文，英文也没有才显示原文。
const LANG_NAMES = {
  zh: "简体中文", en: "English", ru: "Русский",
  fr: "Français", de: "Deutsch", ja: "日本語", ko: "한국어"
};
const LANGS = Object.keys(LANG_NAMES);
// 日期时间按语言本地化；没收录的回退 en-GB（24 小时制）。
const LOCALE = { zh: "zh-CN", en: "en-GB", ru: "ru-RU", fr: "fr-FR", de: "de-DE", ja: "ja-JP", ko: "ko-KR" };

// 系统时区 → 语言。只收语言边界清楚的几个国家；其他时区一律英文。
const TZ_LANG = [
  [/^Asia\/(Shanghai|Chongqing|Harbin|Urumqi|Kashgar|Taipei|Hong_Kong|Macao|Macau)$/, "zh"],
  [/^(Europe\/(Moscow|Kaliningrad|Samara|Saratov|Volgograd|Astrakhan|Ulyanovsk|Kirov)|Asia\/(Yekaterinburg|Omsk|Novosibirsk|Barnaul|Tomsk|Krasnoyarsk|Irkutsk|Chita|Yakutsk|Khandyga|Vladivostok|Ust-Nera|Magadan|Sakhalin|Srednekolymsk|Kamchatka|Anadyr))$/, "ru"],
  [/^(Europe\/(Paris|Monaco)|Indian\/(Reunion|Mayotte)|America\/(Cayenne|Guadeloupe|Martinique|St_Barthelemy|Marigot))$/, "fr"],
  [/^Europe\/(Berlin|Vienna|Zurich|Luxembourg|Busingen)$/, "de"],
  [/^Asia\/Tokyo$/, "ja"],
  [/^Asia\/(Seoul|Pyongyang)$/, "ko"],
];

const DICTS = { en: EN, ru: RU, fr: FR, de: DE, ja: JA, ko: KO };

// 容器化（第二步）新增的文案集中在这里，各语言成组对照，方便一次改全。
// 用法与前面几张表完全一样：key 是中文原文，经 t() 查表。
const EXTRA = {
  en: {
    "模型插件": "Model plugins",
    "仓库容器": "Repository container",
    "模型来源": "Model sources",
    "独立应用": "Standalone apps",
    "没有仓库容器，可在设置里安装": "No repository container. Install one in Settings.",
    "这个容器里还没有来源插件": "No source plugins in this container yet",
    "加载来源失败": "Failed to load sources",
    "重试": "Retry",
    "全部下载": "Download all",
    "已提交 {n} 个文件": "Queued {n} files",
    "已提交 {n} 个文件，{m} 个失败": "Queued {n} files, {m} failed",
    "个实例": "instances",
  },
  ru: {
    "模型插件": "Плагины моделей",
    "仓库容器": "Контейнер репозитория",
    "模型来源": "Источники моделей",
    "独立应用": "Отдельные приложения",
    "没有仓库容器，可在设置里安装": "Нет контейнера репозитория. Установите его в настройках.",
    "这个容器里还没有来源插件": "В этом контейнере пока нет плагинов-источников",
    "加载来源失败": "Не удалось загрузить источники",
    "重试": "Повторить",
    "全部下载": "Скачать все",
    "已提交 {n} 个文件": "Поставлено в очередь файлов: {n}",
    "已提交 {n} 个文件，{m} 个失败": "Поставлено в очередь файлов: {n}, с ошибкой: {m}",
    "个实例": "экз.",
  },
  fr: {
    "模型插件": "Plugins de modèles",
    "仓库容器": "Conteneur de dépôt",
    "模型来源": "Sources de modèles",
    "独立应用": "Applications autonomes",
    "没有仓库容器，可在设置里安装": "Aucun conteneur de dépôt. Installez-en un dans les réglages.",
    "这个容器里还没有来源插件": "Aucun plugin source dans ce conteneur pour l’instant",
    "加载来源失败": "Échec du chargement des sources",
    "重试": "Réessayer",
    "全部下载": "Tout télécharger",
    "已提交 {n} 个文件": "{n} fichiers en file d’attente",
    "已提交 {n} 个文件，{m} 个失败": "{n} fichiers en file d’attente, {m} en échec",
    "个实例": "instances",
  },
  de: {
    "模型插件": "Modell-Plugins",
    "仓库容器": "Repository-Container",
    "模型来源": "Modellquellen",
    "独立应用": "Eigenständige Apps",
    "没有仓库容器，可在设置里安装": "Kein Repository-Container. Installiere einen in den Einstellungen.",
    "这个容器里还没有来源插件": "In diesem Container gibt es noch keine Quellen-Plugins",
    "加载来源失败": "Quellen konnten nicht geladen werden",
    "重试": "Erneut versuchen",
    "全部下载": "Alle herunterladen",
    "已提交 {n} 个文件": "{n} Dateien in die Warteschlange gestellt",
    "已提交 {n} 个文件，{m} 个失败": "{n} Dateien in die Warteschlange gestellt, {m} fehlgeschlagen",
    "个实例": "Instanzen",
  },
  ja: {
    "模型插件": "モデルプラグイン",
    "仓库容器": "リポジトリコンテナ",
    "模型来源": "モデルソース",
    "独立应用": "独立アプリ",
    "没有仓库容器，可在设置里安装": "リポジトリコンテナがありません。設定からインストールしてください。",
    "这个容器里还没有来源插件": "このコンテナにはソースプラグインがまだありません",
    "加载来源失败": "ソースの読み込みに失敗しました",
    "重试": "再試行",
    "全部下载": "すべてダウンロード",
    "已提交 {n} 个文件": "{n} 件のファイルを登録しました",
    "已提交 {n} 个文件，{m} 个失败": "{n} 件のファイルを登録しました（{m} 件失敗）",
    "个实例": "件のインスタンス",
  },
  ko: {
    "模型插件": "모델 플러그인",
    "仓库容器": "저장소 컨테이너",
    "模型来源": "모델 소스",
    "独立应用": "독립 앱",
    "没有仓库容器，可在设置里安装": "저장소 컨테이너가 없습니다. 설정에서 설치하세요.",
    "这个容器里还没有来源插件": "이 컨테이너에는 아직 소스 플러그인이 없습니다",
    "加载来源失败": "소스를 불러오지 못했습니다",
    "重试": "다시 시도",
    "全部下载": "모두 다운로드",
    "已提交 {n} 个文件": "파일 {n}개를 등록했습니다",
    "已提交 {n} 个文件，{m} 个失败": "파일 {n}개를 등록했습니다 ({m}개 실패)",
    "个实例": "개 인스턴스",
  },
};
Object.keys(EXTRA).forEach(lang => Object.assign(DICTS[lang], EXTRA[lang]));

// 标题旁「?」的提示文案：说明性小字从界面挪到这里，只在悬停/聚焦时露出。
// 写法与前两张表一致，key 是中文原句；中文不查表，直接用 key 本身。
const TIPS = {
  en: {
    "必须是模型目录本身或它的子目录": "Must be the model directory itself or a subdirectory of one",
    "只在这些目录里查找 llama-server": "llama-server is looked up in these directories only",
    "点选即生效并写入配置，不用再点保存": "Clicking applies and saves right away, no extra save needed",
    "留空表示不指定；上面点选哪一份才用哪一份，改这里要点保存": "Empty means no override; the runtime picked above is the one used. Saving is needed here.",
    "只让本机访问填 127.0.0.1，要让局域网访问填 0.0.0.0；改完需重启": "127.0.0.1 for this machine only, 0.0.0.0 for LAN access; restart to apply",
    "接口与界面监听的端口，改完需重启": "Port for the API and this interface; restart to apply",
    "0 表示不限；超限时先卸掉空闲的模型": "0 means no limit; idle models are unloaded first",
    "越严格越不容易 OOM，代价是上下文或 GPU 层数更低": "Stricter means less OOM risk, at the cost of smaller context or fewer GPU layers",
    "加载模型时才会启动运行时，卸载后自动结束": "The runtime starts when a model loads and exits once everything is unloaded",
    "同一个模型可以同时加载多份，请求里把 model 填成实例 ID 就能指定其中一份": "A model can be loaded several times; pass an instance ID as model to pick one",
    "同一个模型可以存多套，切到哪套就用哪套加载": "Each model can keep several sets; the selected one is used to load",
    "同一个模型可以存多套，切换即用": "Several sets per model; switching takes effect at once",
    "留空由系统挑一个空闲端口": "Leave it empty and a free port is picked",
    "只影响这一份实例，不选则跟随全局默认": "Affects this instance only; empty follows the global default",
    "含空格的参数请用引号包起来": "Quote any argument that contains spaces",
    "不勾选则这组参数只作用于本次实例": "If unchecked, these settings apply to this instance only",
    "连不上模型社区，本地模型不受影响": "Model hub unreachable; local models still work",
    "来源已加载，但没有可用的仓库容器": "Sources loaded, but no usable repository container",
    "读取运行时列表失败：": "Failed to read the runtime list: ",
  },
  ru: {
    "必须是模型目录本身或它的子目录": "Должен быть самим каталогом моделей или его подкаталогом",
    "只在这些目录里查找 llama-server": "llama-server ищется только в этих каталогах",
    "点选即生效并写入配置，不用再点保存": "Выбор сразу применяется и сохраняется, отдельно сохранять не нужно",
    "留空表示不指定；上面点选哪一份才用哪一份，改这里要点保存": "Пусто — без переопределения; используется выбранный выше. Здесь нужно сохранение.",
    "只让本机访问填 127.0.0.1，要让局域网访问填 0.0.0.0；改完需重启": "127.0.0.1 — только этот компьютер, 0.0.0.0 — доступ из локальной сети; нужен перезапуск",
    "接口与界面监听的端口，改完需重启": "Порт API и этого интерфейса; нужен перезапуск",
    "0 表示不限；超限时先卸掉空闲的模型": "0 — без ограничений; сначала выгружаются простаивающие модели",
    "越严格越不容易 OOM，代价是上下文或 GPU 层数更低": "Строже — меньше риск OOM, но меньше контекст или слоёв на GPU",
    "加载模型时才会启动运行时，卸载后自动结束": "Рантайм запускается при загрузке модели и завершается после полной выгрузки",
    "同一个模型可以同时加载多份，请求里把 model 填成实例 ID 就能指定其中一份": "Модель можно загрузить несколько раз; укажите ID экземпляра в поле model",
    "同一个模型可以存多套，切到哪套就用哪套加载": "Для модели можно хранить несколько наборов; загрузка идёт с выбранным",
    "同一个模型可以存多套，切换即用": "Несколько наборов на модель; переключение действует сразу",
    "留空由系统挑一个空闲端口": "Оставьте пустым — свободный порт выберется автоматически",
    "只影响这一份实例，不选则跟随全局默认": "Только для этого экземпляра; пусто — глобальное значение",
    "含空格的参数请用引号包起来": "Аргументы с пробелами заключайте в кавычки",
    "不勾选则这组参数只作用于本次实例": "Без галочки эти параметры действуют только на этот экземпляр",
    "连不上模型社区，本地模型不受影响": "Хаб недоступен; локальные модели работают",
    "来源已加载，但没有可用的仓库容器": "Источники загружены, но контейнера репозитория нет",
    "读取运行时列表失败：": "Не удалось получить список рантаймов: ",
  },
  fr: {
    "必须是模型目录本身或它的子目录": "Doit être le dossier des modèles lui-même ou l’un de ses sous-dossiers",
    "只在这些目录里查找 llama-server": "llama-server n’est cherché que dans ces dossiers",
    "点选即生效并写入配置，不用再点保存": "Un clic applique et enregistre aussitôt, rien d’autre à sauvegarder",
    "留空表示不指定；上面点选哪一份才用哪一份，改这里要点保存": "Vide : aucune surcharge ; c’est celui choisi ci-dessus qui sert. Ici il faut enregistrer.",
    "只让本机访问填 127.0.0.1，要让局域网访问填 0.0.0.0；改完需重启": "127.0.0.1 pour cette machine seule, 0.0.0.0 pour le réseau local ; redémarrage requis",
    "接口与界面监听的端口，改完需重启": "Port de l’API et de cette interface ; redémarrage requis",
    "0 表示不限；超限时先卸掉空闲的模型": "0 : pas de limite ; les modèles inactifs sont déchargés en premier",
    "越严格越不容易 OOM，代价是上下文或 GPU 层数更低": "Plus strict : moins de risque d’OOM, mais contexte ou couches GPU réduits",
    "加载模型时才会启动运行时，卸载后自动结束": "Le runtime démarre au chargement et s’arrête après le déchargement complet",
    "同一个模型可以同时加载多份，请求里把 model 填成实例 ID 就能指定其中一份": "Un modèle peut être chargé plusieurs fois ; indiquez un ID d’instance dans model",
    "同一个模型可以存多套，切到哪套就用哪套加载": "Plusieurs jeux par modèle ; celui sélectionné sert au chargement",
    "同一个模型可以存多套，切换即用": "Plusieurs jeux par modèle ; le changement s’applique aussitôt",
    "留空由系统挑一个空闲端口": "Laissez vide : un port libre sera choisi",
    "只影响这一份实例，不选则跟随全局默认": "Concerne cette instance seulement ; vide : valeur globale",
    "含空格的参数请用引号包起来": "Mettez entre guillemets tout argument contenant un espace",
    "不勾选则这组参数只作用于本次实例": "Décoché : ces réglages ne valent que pour cette instance",
    "连不上模型社区，本地模型不受影响": "Hub inaccessible ; les modèles locaux fonctionnent",
    "来源已加载，但没有可用的仓库容器": "Sources chargées, mais aucun conteneur de dépôt utilisable",
    "读取运行时列表失败：": "Échec de la lecture de la liste des runtimes : ",
  },
  de: {
    "必须是模型目录本身或它的子目录": "Muss das Modellverzeichnis selbst oder ein Unterordner davon sein",
    "只在这些目录里查找 llama-server": "llama-server wird nur in diesen Ordnern gesucht",
    "点选即生效并写入配置，不用再点保存": "Ein Klick übernimmt und speichert sofort, kein extra Speichern nötig",
    "留空表示不指定；上面点选哪一份才用哪一份，改这里要点保存": "Leer: keine Vorgabe; genutzt wird der oben gewählte. Hier ist Speichern nötig.",
    "只让本机访问填 127.0.0.1，要让局域网访问填 0.0.0.0；改完需重启": "127.0.0.1 nur dieser Rechner, 0.0.0.0 für das LAN; Neustart erforderlich",
    "接口与界面监听的端口，改完需重启": "Port für API und diese Oberfläche; Neustart erforderlich",
    "0 表示不限；超限时先卸掉空闲的模型": "0: kein Limit; zuerst werden ungenutzte Modelle entladen",
    "越严格越不容易 OOM，代价是上下文或 GPU 层数更低": "Strenger: weniger OOM-Risiko, dafür kleinerer Kontext oder weniger GPU-Layer",
    "加载模型时才会启动运行时，卸载后自动结束": "Die Runtime startet beim Laden und endet, wenn alles entladen ist",
    "同一个模型可以同时加载多份，请求里把 model 填成实例 ID 就能指定其中一份": "Ein Modell lässt sich mehrfach laden; eine Instanz-ID in model wählt eine davon",
    "同一个模型可以存多套，切到哪套就用哪套加载": "Mehrere Sätze pro Modell; geladen wird mit dem ausgewählten",
    "同一个模型可以存多套，切换即用": "Mehrere Sätze pro Modell; Umschalten wirkt sofort",
    "留空由系统挑一个空闲端口": "Leer lassen: ein freier Port wird gewählt",
    "只影响这一份实例，不选则跟随全局默认": "Gilt nur für diese Instanz; leer: globale Vorgabe",
    "含空格的参数请用引号包起来": "Argumente mit Leerzeichen in Anführungszeichen setzen",
    "不勾选则这组参数只作用于本次实例": "Ohne Haken gelten diese Einstellungen nur für diese Instanz",
    "连不上模型社区，本地模型不受影响": "Hub nicht erreichbar; lokale Modelle laufen weiter",
    "来源已加载，但没有可用的仓库容器": "Quellen geladen, aber kein nutzbarer Repository-Container",
    "读取运行时列表失败：": "Laufzeitliste konnte nicht gelesen werden: ",
  },
  ja: {
    "必须是模型目录本身或它的子目录": "モデルディレクトリ本体か、そのサブディレクトリを指定してください",
    "只在这些目录里查找 llama-server": "llama-server はこれらのディレクトリだけを検索します",
    "点选即生效并写入配置，不用再点保存": "クリックで即適用・保存されます。保存操作は不要です",
    "留空表示不指定；上面点选哪一份才用哪一份，改这里要点保存": "空欄なら指定なし。上で選んだものが使われます。ここは保存が必要です",
    "只让本机访问填 127.0.0.1，要让局域网访问填 0.0.0.0；改完需重启": "この端末だけなら 127.0.0.1、LAN 公開なら 0.0.0.0。変更後は再起動が必要です",
    "接口与界面监听的端口，改完需重启": "API とこの画面が待ち受けるポート。変更後は再起動が必要です",
    "0 表示不限；超限时先卸掉空闲的模型": "0 は無制限。超過時はアイドル中のモデルから解放します",
    "越严格越不容易 OOM，代价是上下文或 GPU 层数更低": "厳しくするほど OOM しにくくなりますが、コンテキストや GPU レイヤーは減ります",
    "加载模型时才会启动运行时，卸载后自动结束": "ランタイムはモデル読み込み時に起動し、すべて解放すると終了します",
    "同一个模型可以同时加载多份，请求里把 model 填成实例 ID 就能指定其中一份": "同じモデルを複数読み込めます。model にインスタンス ID を入れて指定します",
    "同一个模型可以存多套，切到哪套就用哪套加载": "1 つのモデルに複数のセットを保存でき、選択中のもので読み込みます",
    "同一个模型可以存多套，切换即用": "1 つのモデルに複数セットを保存でき、切り替えは即反映されます",
    "留空由系统挑一个空闲端口": "空欄なら空いているポートを自動で選びます",
    "只影响这一份实例，不选则跟随全局默认": "このインスタンスだけに適用。未選択なら全体の既定に従います",
    "含空格的参数请用引号包起来": "空白を含む引数は引用符で囲んでください",
    "不勾选则这组参数只作用于本次实例": "チェックしない場合、この設定は今回のインスタンスだけに適用されます",
    "连不上模型社区，本地模型不受影响": "モデルハブに接続できません。ローカルモデルは影響を受けません",
    "来源已加载，但没有可用的仓库容器": "ソースは読み込まれましたが、利用できるリポジトリコンテナがありません",
    "读取运行时列表失败：": "ランタイム一覧の取得に失敗しました：",
  },
  ko: {
    "必须是模型目录本身或它的子目录": "모델 디렉터리 자체 또는 그 하위 디렉터리여야 합니다",
    "只在这些目录里查找 llama-server": "이 디렉터리에서만 llama-server를 찾습니다",
    "点选即生效并写入配置，不用再点保存": "클릭하면 바로 적용·저장됩니다. 따로 저장할 필요 없습니다",
    "留空表示不指定；上面点选哪一份才用哪一份，改这里要点保存": "비우면 지정하지 않음. 위에서 고른 것이 사용됩니다. 여기서는 저장이 필요합니다",
    "只让本机访问填 127.0.0.1，要让局域网访问填 0.0.0.0；改完需重启": "이 컴퓨터만 쓰려면 127.0.0.1, LAN 공개는 0.0.0.0. 변경 후 재시작이 필요합니다",
    "接口与界面监听的端口，改完需重启": "API와 이 화면이 수신하는 포트. 변경 후 재시작이 필요합니다",
    "0 表示不限；超限时先卸掉空闲的模型": "0은 무제한. 초과 시 유휴 모델부터 해제합니다",
    "越严格越不容易 OOM，代价是上下文或 GPU 层数更低": "엄격할수록 OOM 위험은 줄지만 컨텍스트나 GPU 레이어가 줄어듭니다",
    "加载模型时才会启动运行时，卸载后自动结束": "런타임은 모델을 로드할 때 시작되고 모두 해제하면 종료됩니다",
    "同一个模型可以同时加载多份，请求里把 model 填成实例 ID 就能指定其中一份": "같은 모델을 여러 번 로드할 수 있습니다. model에 인스턴스 ID를 넣어 지정합니다",
    "同一个模型可以存多套，切到哪套就用哪套加载": "모델마다 여러 세트를 저장할 수 있고, 선택한 세트로 로드합니다",
    "同一个模型可以存多套，切换即用": "모델마다 여러 세트 저장 가능, 전환은 즉시 적용됩니다",
    "留空由系统挑一个空闲端口": "비우면 빈 포트를 자동으로 고릅니다",
    "只影响这一份实例，不选则跟随全局默认": "이 인스턴스에만 적용. 비우면 전역 기본값을 따릅니다",
    "含空格的参数请用引号包起来": "공백이 있는 인수는 따옴표로 감싸세요",
    "不勾选则这组参数只作用于本次实例": "체크하지 않으면 이 설정은 이번 인스턴스에만 적용됩니다",
    "连不上模型社区，本地模型不受影响": "모델 허브에 연결할 수 없습니다. 로컬 모델은 그대로 동작합니다",
    "来源已加载，但没有可用的仓库容器": "소스는 로드되었지만 사용할 수 있는 저장소 컨테이너가 없습니다",
    "读取运行时列表失败：": "런타임 목록을 읽지 못했습니다: ",
  },
};
Object.keys(TIPS).forEach(lang => Object.assign(DICTS[lang], TIPS[lang]));

// 有保存的选择先用；否则按系统时区挑；时区能取到但不在支持范围时用英文；
// 连时区都取不到，才退到浏览器语言，仍认不出就用中文（默认）。
function detectLang(){
  let tz = "";
  try { tz = Intl.DateTimeFormat().resolvedOptions().timeZone || ""; } catch(e) { }
  if(tz){
    for(const [re, lang] of TZ_LANG) if(re.test(tz)) return lang;
    return "en";
  }
  const nav = String(navigator.language || "").toLowerCase();
  if(nav.startsWith("zh")) return "zh";
  const two = nav.slice(0, 2);
  return LANGS.includes(two) ? two : "zh";
}

// 语言归内核：壳子里 <html lang> 就是当前实例的界面语言，
// 产品页跟着它走，自己的 localStorage 只在老形态（-legacy）里兜底。
let LANG = (() => {
  const html = (document.documentElement.lang || "").slice(0, 2).toLowerCase();
  if (LANGS.includes(html)) return html;
  const q = new URLSearchParams(location.search).get("lang");
  if (LANGS.includes(q)) return q;
  const v = localStorage.getItem("use.lang");
  if (LANGS.includes(v)) return v;
  return detectLang();
})();

function t(s, vars){
  if (s === undefined || s === null) return "";
  let out = s;
  if (LANG !== "zh") {
    const d = DICTS[LANG];
    if (d && d[s] !== undefined) out = d[s];
    else if (DICTS.en[s] !== undefined) out = DICTS.en[s];
  }
  if (vars) for (const k in vars) out = out.split("{" + k + "}").join(vars[k]);
  return out;
}

function applyI18n(root){
  const scope = root || document;
  scope.querySelectorAll("[data-i18n]").forEach(el => { el.textContent = t(el.dataset.i18n); });
  scope.querySelectorAll("[data-i18n-html]").forEach(el => { el.innerHTML = t(el.dataset.i18nHtml); });
  scope.querySelectorAll("[data-i18n-title]").forEach(el => { el.title = t(el.dataset.i18nTitle); });
  scope.querySelectorAll("[data-i18n-ph]").forEach(el => { el.placeholder = t(el.dataset.i18nPh); });
  // 问号提示的文案也走同一套字典：data-tip 里写的是中文 key，不是硬编码文案。
  scope.querySelectorAll(".q[data-tip]").forEach(el => {
    el.textContent = "?";
    el.dataset.tip = t(el.dataset.tip);
    el.setAttribute("aria-label", el.dataset.tip);
  });
  const sel = document.querySelector("#c_lang");
  if (sel) sel.value = LANG;
  document.documentElement.lang = LANG;
}

// 语言只在设置页里改；整页重载最省事，避免留下半新半旧的界面。
function setLang(l){
  if (!LANGS.includes(l)) return;
  localStorage.setItem("use.lang", l);
  if (new URLSearchParams(location.search).has("lang")) {
    history.replaceState(null, "", location.pathname + location.hash);
  }
  location.reload();
}

// ---------- 与后端的连接状态 ----------
let lastOK = 0;
// backendUp 决定界面敢不敢沿用上一次的实例状态：后端被关掉以后，内存里
// 那份「哪些模型正在跑」已经不可信，界面必须切成「未知」，不能继续显示
// 成还活着，否则用户会以为进程还在。
let backendUp = true;
function setConn(ok){
  const changed = backendUp !== ok;
  backendUp = ok;
  const p = document.querySelector("#connPill");
  if (!p) return;
  p.className = "pill " + (ok ? "ok" : "bad");
  const d = document.querySelector("#connDot");
  if (d) d.className = "dot " + (ok ? "ok" : "err");
  const s = document.querySelector("#connText");
  if (s) s.textContent = t(ok ? "已连接" : "连接中断");
  p.title = t(ok ? "与 USE 后端的连接正常" : "无法连接 USE 后端，正在重试");
  if (changed) {
    if (!ok) {
      // 顶栏的「已加载 / 并发」也一并退回未知，避免断线后还挂着旧数字。
      const a = document.querySelector("#sLoaded");
      if (a) a.textContent = "—";
      const b = document.querySelector("#sConc");
      if (b) b.textContent = "—";
    }
    try { renderInstances(); } catch(e){}
    try { renderModels(); } catch(e){}
    try { syncModelPage(); } catch(e){}
  }
}

let models = [], instances = [], jobs = [], status = {}, settings = null, hubModels = [], openRepo = null;

async function api(path, opts){
  opts = Object.assign({cache: "no-store"}, opts || {});
  const ms = opts.timeout || 25000;
  delete opts.timeout;
  // 后端卡住（比如磁盘忙、进程僵住）时不要让界面无限转圈。
  if(!opts.signal && typeof AbortSignal !== "undefined" && AbortSignal.timeout){
    try { opts.signal = AbortSignal.timeout(ms); } catch(e){}
  }
  let r;
  try {
    r = await fetch(path, opts);
  } catch(e){
    // 只有网络层失败才算"连不上后端"；HTTP 4xx/5xx 属于业务错误，链路是通的
    setConn(false);
    if(e && e.name === "TimeoutError") throw new Error(t("请求超时，后端可能正忙"));
    throw e;
  }
  lastOK = Date.now();
  setConn(true);
  let j = {};
  try { j = await r.json(); } catch(e) {}
  // 带上后端给的错误码（比如魔搭的 offline），调用方据此给不同提示。
  if(!r.ok){ const e = new Error(j.error || ("HTTP " + r.status)); e.code = j.code || ""; throw e; }
  return j;
}
// 提示条自己带容器：壳子里没有 #toasts 时不能因为找不到父节点把整段操作打断，
// 否则「目录为空」这种小错会变成一句 JS 异常，用户看不到任何原因。
function toast(msg, kind){
  let box = $("#toasts");
  if(!box){
    box = document.createElement("div");
    box.id = "toasts";
    box.className = "toasts";
    document.body.appendChild(box);
  }
  const el = document.createElement("div");
  el.className = "toast " + (kind||"");
  el.textContent = msg;
  box.appendChild(el);
  setTimeout(()=>el.remove(), 5000);
}

// 把 exit code / 系统错误翻成能看懂的原因，原始信息留在悬停提示里。
function explainErr(err){
  const s = String(err||"");
  if(/0xC0000135|3221225781|DLL_NOT_FOUND/i.test(s)) return t("缺少 DLL 依赖");
  if(/0xC000007B|3221225643/i.test(s)) return t("DLL 位数不匹配");
  if(/not a valid Win32 application/i.test(s)) return t("不是可执行文件，或位数不符");
  if(/0xC0000142|3221225794/i.test(s)) return t("DLL 初始化失败");
  if(/access is denied|拒绝访问/i.test(s)) return t("没有执行权限");
  if(/syntax is incorrect|文件名、目录名或卷标语法不正确/i.test(s)) return t("路径格式不正确");
  if(/no such file|cannot find|文件不存在/i.test(s)) return t("文件不存在");
  if(/timeout|超时/i.test(s)) return t("启动超时");
  const e = s.replace(/^该文件不可用:\s*/, "").replace(/^无法执行:\s*/, "").trim();
  return e || t("不可用");
}

// 被 US 内核反代时，外壳会注入 __USE_BASE__ 前缀。托管形态下浏览器实际访问的是
// 内核 origin + 插件前缀，监听端口由平台/组装配置分配；运行时页的绑定 host/port
// 仅作只读展示，保存时把原 listen 原样回传，不把内核入口地址写回引擎配置。
const USE_BASE = window.__USE_BASE__ || "";
const USE_MANAGED = !!USE_BASE;
function usePublicOrigin(){ return USE_MANAGED ? location.origin + USE_BASE : ""; }

async function refreshStatus(){
  try {
    status = await api("/api/engine/status");
    st("#verLine", "v" + status.version + (status.commit && status.commit!=="none" ? " · " + status.commit : ""));
    st("#listenLine", USE_MANAGED ? location.host : (status.listen || ""));
    st("#sDirs", (status.model_dirs||[]).join(" · ") || t("未配置目录"));
    st("#sLoadedSub", (status.loaded||0) + " " + t("就绪") + " / " + (instances.length||0) + " " + t("实例"));
    const rt = status.runtime || {};
    // 「运行中」只算就绪的；正在启动的进程单独说成「加载中」，
    // 否则刚点完加载、进程已经在跑，顶栏还喊「空闲」，看着像没动静。
    const liveInst = instances || [];
    const nReady = liveInst.length ? liveInst.filter(i => i.state === "ready").length : (status.loaded || 0);
    const nStart = liveInst.filter(i => i.state === "starting").length;
    const running = nReady > 0;
    st("#sBackend", rt.backend || "—");
    st("#sRtVer", rt.version ? ("llama.cpp " + rt.version + " · " + (running ? t("运行中") : nStart ? t("加载中") : t("未加载模型")))
      : (rt.ok ? t("已就绪") : t("未配置")));
    renderDash();
  } catch(e) { console.warn(e); }
}

// ---------- 概览页看板 ----------
// 信息尽量一屏看完：模型规模、显存、并行、魔搭可达性、服务与构建。
// 模型统计只来自 /api/models 的 stats，服务端扫目录有成本，所以 30 秒才取一次。
let dashStats = { total:0, total_size:0, vision:0, fav:0, recent:0, broken:0, dirs:[] };
let dashAt = 0;

function setText(sel, v){
  const el = document.querySelector(sel);
  if(!el) return null;
  el.textContent = v;
  return el;
}

async function refreshDashStats(force){
  if(!force && Date.now() - dashAt < 30000) return;
  dashAt = Date.now();
  try {
    const j = await api("/api/models?limit=1");
    dashStats = Object.assign({}, dashStats, j.stats || {});
    dashStats.dirs = j.dirs || dashStats.dirs || [];
    renderDash();
  } catch(e){ /* 扫描失败不影响其它卡片，下次再来 */ }
}

// 构建时间是 UTC 的 RFC3339，界面上换成本机时间更好读。
function fmtBuilt(s){
  if(!s) return "—";
  const d = new Date(s);
  if(isNaN(d.getTime())) return s;
  const p = n => String(n).padStart(2, "0");
  return d.getFullYear() + "-" + p(d.getMonth() + 1) + "-" + p(d.getDate()) + " " +
         p(d.getHours()) + ":" + p(d.getMinutes());
}

function renderDash(){
  const st = status || {};
  const rt = st.runtime || {};
  const hw = st.hardware || {};
  const ready = (instances || []).filter(i => i.state === "ready");
  const starting = (instances || []).filter(i => i.state === "starting");
  const stopping = (instances || []).filter(i => i.state === "stopping");
  const crashed = (instances || []).filter(i => i.state === "crashed");
  const total = (dashStats.total != null) ? dashStats.total : 0;
  const size = dashStats.total_size || 0;

  // 卡片 1：本地模型 + 目录数 / 总体积
  setText("#sModels", fmtNum(total));
  const dirs = st.model_dirs || [];
  setText("#sDirs", dirs.length ? (dirs.length + " " + t("个目录") + " · " + fmtGB(size)) : t("未配置目录"));

  // 卡片 2：已加载实例
  setText("#sLoaded", String(ready.length));
  setText("#sLoadedSub", ready.length + " " + t("就绪") + " / " + (instances || []).length + " " + t("实例") +
    (starting.length ? " · " + starting.length + " " + t("加载中") : "") +
    (stopping.length ? " · " + stopping.length + " " + t("卸载中") : "") +
    (crashed.length ? " · " + crashed.length + " " + t("异常退出") : ""));

  // 卡片 3：运行时
  setText("#sBackend", rt.backend || "—");
  setText("#sRtVer", rt.ok ? ("llama.cpp " + (rt.version || "?") + " · " + (ready.length ? t("运行中") : t("空闲"))) : t("未配置"));

  // 卡片 4：显存占用
  if(hw.vram_total_mb > 0){
    const free = hw.vram_free_mb || 0;
    const usedMB = Math.max(0, hw.vram_total_mb - free);
    setText("#sVram", Math.round(usedMB * 100 / hw.vram_total_mb) + "%");
    const g = (hw.gpus || [])[0] || {};
    setText("#sGpu", (g.name || t("显卡")) + " · " + t("空闲") + " " + fmtGB(free * 1048576));
  } else {
    setText("#sVram", "—");
    setText("#sGpu", t("没有探测到 NVIDIA 显卡"));
  }

  // 卡片 5：并行能力（各就绪实例的并行数之和）
  setText("#sConc", String(ready.reduce((a, i) => a + (i.parallel || 0), 0)));

  // 卡片 6：魔搭可达性——离线只影响仓库，本地一律可用
  const offline = !!st.hub_offline;
  setText("#sHub", !backendUp ? t("未知") : (offline ? t("离线") : t("在线")));
  setText("#sHubSub", offline ? t("连不上模型社区，本地模型不受影响") : "");

  // 服务信息
  setText("#dVer", "v" + (st.version || "—") + (st.commit && st.commit !== "none" ? " · " + st.commit : ""));
  setText("#dBuilt", fmtBuilt(st.build_time));
  setText("#dUp", st.uptime_sec ? fmtDur(st.uptime_sec) : "—");
  setText("#dListen", USE_MANAGED ? location.host : (st.listen || "—"));
  setText("#dV1", USE_MANAGED ? (usePublicOrigin() + "/v1")
    : (st.listen ? "http://" + st.listen + "/v1" : "—"));
  setText("#dDirs", dirs.length ? dirs.join("\n") : t("未配置目录"));
  setText("#dSize", total + " " + t("个模型") + " · " + fmtGB(size));

  // 模型概览
  setText("#dTotal", fmtNum(total));
  setText("#dVision", fmtNum(dashStats.vision || 0));
  setText("#dFav", fmtNum(dashStats.fav || 0));
  setText("#dRecent", fmtNum(dashStats.recent || 0));
  const broken = dashStats.broken || 0;
  const bk = setText("#dBroken", fmtNum(broken));
  if(bk) bk.className = broken ? "bad" : "";
  const running = (jobs || []).filter(j => j.state === "running").length;
  const done = (jobs || []).filter(j => j.state === "done").length;
  const failed = (jobs || []).filter(j => j.state === "failed").length;
  const jd = setText("#dJobs", running + " " + t("进行中") + " · " + done + " " + t("完成") + " · " + failed + " " + t("失败"));
  if(jd) jd.className = failed ? "warn" : "";
}

async function refreshModels(){
  await loadFavorites();
  await loadLibrary(true);
}

// ---------- 模型库：服务端查询 / 收藏 / 批量 / 分页 ----------
// 过滤、排序、分页都由 /api/models 在服务端完成，前端只渲染拿到的这一页；
// 大目录下不必把几千条记录塞进浏览器再自己筛。
const LIB_PAGE = 60;
let modelFilterMode = "all";
let modelTotalSize = 0;
let modelView = (localStorage.getItem("use.modelView") === "grid") ? "grid" : "list";
let modelSort = localStorage.getItem("use.modelSort") || "name";
let modelPin = localStorage.getItem("use.modelPin") === "1";
let favs = new Set();
let lib = { total:0, totalAll:0, hasMore:false, stats:{}, sel:new Set(), busy:false };
let searchTimer = null;

function onSearchInput(){
  const clr = $("#modelClr");
  const el = $("#modelFilter");
  if(clr) clr.style.display = (el && el.value) ? "block" : "none";
  clearTimeout(searchTimer);
  searchTimer = setTimeout(() => loadLibrary(true), 220);
}

async function loadFavorites(){
  try {
    const j = await api("/api/models/favorites");
    favs = new Set(j.paths || []);
  } catch(e){ /* 收藏读不到不影响列表 */ }
}

async function loadLibrary(reset){
  if(lib.busy) return;
  lib.busy = true;
  const wrap = $("#modelWrap");
  const offset = reset ? 0 : models.length;
  // 只有本来就没有数据时才放「扫描中」：否则重扫先把列表清空，页面高度塌陷，
  // 滚动条会被浏览器夹到顶部，重扫完也回不来。
  if(reset && wrap && !models.length) wrap.innerHTML = '<div class="empty">' + t("扫描中…") + '</div>';
  const qs = new URLSearchParams({
    q: (($("#modelFilter") && $("#modelFilter").value.trim()) || ""),
    filter: modelFilterMode,
    sort: modelSort,
    offset: String(offset),
    limit: String(LIB_PAGE)
  });
  if(modelPin) qs.set("pin", "1");
  try {
    const j = await api("/api/models?" + qs.toString());
    modelDirs = j.dirs || [];
    lib.total = j.total || 0;
    lib.totalAll = j.total_all || 0;
    lib.hasMore = !!j.has_more;
    lib.stats = j.stats || {};
    modelTotalSize = (lib.stats.total_size != null) ? lib.stats.total_size : (j.total_size || 0);
    const rows = j.models || [];
    models = reset ? rows : models.concat(rows);
    rows.forEach(m => { if(m.fav) favs.add(m.path); else favs.delete(m.path); });
    const grand = (lib.stats.total != null) ? lib.stats.total : lib.totalAll;
    st("#sModels", grand);
    st("#modelSub", grand + " " + t("个本地模型"));
    renderModels();
    // 列表是刚拿到的，里面的 loaded 字段来自后端的快照；用当前实例状态盖一遍，
    // 否则刷完页面正好有个崩掉/在跑的实例，这一格会退成"—"。
    syncLoadedState(true);
  } catch(e) {
    if(wrap) wrap.innerHTML = '<div class="empty">' + t("扫描失败：") + esc(e.message) + '</div>';
  } finally {
    lib.busy = false;
  }
}

// 滚到底自动续一页，省得大库还要一下下点「加载更多」。
function onModelScroll(){
  const w = $("#modelWrap");
  if(!w || !lib.hasMore || lib.busy) return;
  if(w.scrollTop + w.clientHeight >= w.scrollHeight - 140) loadLibrary(false);
}

// 收藏存在服务端，换浏览器、换机器看到的是同一份。
async function toggleFav(path, ev){
  if(ev){ ev.stopPropagation(); ev.preventDefault(); }
  const on = !favs.has(path);
  try {
    const r = await api("/api/models/favorites", {method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({path: path, on: on})});
    favs = new Set(r.paths || []);
    models.forEach(m => { if(m.path === path) m.fav = on; });
    if(modelFilterMode === "starred" || modelPin) loadLibrary(true);
    else renderModels();
  } catch(e){ toast(e.message, "err"); }
}

function clearModelFilter(){
  const el = $("#modelFilter");
  if(el){ el.value = ""; el.focus(); }
  const clr = $("#modelClr");
  if(clr) clr.style.display = "none";
  loadLibrary(true);
}
function setModelFilter(f){
  modelFilterMode = f || "all";
  lib.sel.clear();
  syncModelControls();
  loadLibrary(true);
}
function togglePin(){
  modelPin = !modelPin;
  try { localStorage.setItem("use.modelPin", modelPin ? "1" : "0"); } catch(e){}
  syncModelControls();
  loadLibrary(true);
}
function setModelView(v){
  modelView = v === "grid" ? "grid" : "list";
  try { localStorage.setItem("use.modelView", modelView); } catch(e){}
  renderModels();
}
function onSortChange(v){
  modelSort = v || "name";
  try { localStorage.setItem("use.modelSort", modelSort); } catch(e){}
  loadLibrary(true);
}
function syncModelControls(){
  const q = $("#modelFilter");
  const clr = $("#modelClr");
  if(clr) clr.style.display = (q && q.value) ? "block" : "none";
  document.querySelectorAll("#modelChips .chip").forEach(b => b.classList.toggle("on", b.dataset.f === modelFilterMode));
  const pin = $("#pinChip");
  if(pin) pin.classList.toggle("on", modelPin);
  document.querySelectorAll("#modelView button").forEach(b => b.classList.toggle("on", b.dataset.v === modelView));
  const s = $("#modelSort");
  if(s && s.value !== modelSort) s.value = modelSort;
  updateBulkBar();
}

// ---------- 批量选择 ----------
function toggleSel(path, on){
  if(on) lib.sel.add(path); else lib.sel.delete(path);
  renderModels();
}
function selAllPage(on){
  models.forEach(m => { if(on) lib.sel.add(m.path); else lib.sel.delete(m.path); });
  renderModels();
}
function clearSel(){
  lib.sel.clear();
  renderModels();
}
function updateBulkBar(){
  const bar = $("#bulkBar");
  if(!bar) return;
  const n = lib.sel.size;
  bar.style.display = n ? "flex" : "none";
  const info = $("#bulkInfo");
  if(info) info.textContent = t("已选 {n}", {n: n});
  const all = $("#selAll");
  if(all) all.checked = models.length > 0 && models.every(m => lib.sel.has(m.path));
}

// 批量加载走服务端：按顺序起进程（并发会抢显存），返回每个的成功/失败。
async function bulkAction(kind){
  if(!lib.sel.size) return;
  const paths = [...lib.sel];
  try {
    toast(kind === "load"
      ? t("正在批量加载 {n} 个模型…", {n: paths.length})
      : t("正在批量卸载 {n} 个模型…", {n: paths.length}));
    const r = await api("/api/instances/batch", {method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({action: kind, paths: paths, use: kind === "load" ? "quick" : ""}), timeout: 600000});
    const okN = r.ok || 0, badN = r.failed || 0;
    toast(badN ? t("完成 {ok} 个，失败 {bad} 个", {ok: okN, bad: badN}) : t("已完成 {ok} 个", {ok: okN}),
      badN ? "err" : "ok");
    if(badN){
      const first = (r.results || []).find(x => !x.ok);
      if(first) console.warn("批量操作失败：", first.path, first.error);
    }
    lib.sel.clear();
    refreshInstances();
    loadLibrary(true);
  } catch(e){ toast(e.message, "err"); }
}

// 过滤和排序已交给后端（/api/models?q=&filter=&sort=），这里不再本地重算。

function renderModelStats(){
  const el = $("#modelStats");
  if(!el) return;
  const st = lib.stats || {};
  const total = (st.total != null) ? st.total : lib.totalAll;
  const dirs = modelDirs.join("  ·  ");
  el.innerHTML =
    `<span>${t("共 {n} 个模型", {n: "<b>" + total + "</b>"})} · ${t("总占用 {s}", {s: "<b>" + fmtGB(modelTotalSize) + "</b>"})}</span>` +
    (lib.total !== total ? `<span>${t("匹配")} <b>${lib.total}</b></span>` : "") +
    `<span>${t("已加载")} <b>${backendUp ? (st.loaded || 0) : "—"}</b></span>` +
    `<span>${t("视觉")} <b>${st.vision || 0}</b></span>` +
    `<span>${t("收藏")} <b>${st.fav || 0}</b></span>` +
    (st.broken ? `<span class="bad">${t("异常")} <b>${st.broken}</b></span>` : "") +
    (dirs ? `<span class="dirs" title="${esc(dirs)}">${esc(dirs)}</span>`
          : `<span>${t("未配置目录")}</span>`);
}

// 加载阶段的中文说明，对应后端 instance.phase。
const PHASES = {spawn:"启动进程", metadata:"读取模型信息", tensors:"加载权重", context:"分配上下文", serving:"启动服务", ready:"就绪"};
function phaseText(p){ return PHASES[p] ? t(PHASES[p]) : ""; }

function statePill(m){
  if(!backendUp) return `<span class="pill bad">${t("状态未知")}</span>`;
  if(m.loaded === "ready") return `<span class="pill ok"><span class="dot ok"></span>${t("已加载")}</span>`;
  if(m.loaded === "starting"){
    const p = Math.min(99, Math.max(1, m.progress || 1));
    return `<span class="pill"><span class="dot warn"></span>${t("加载中")} <b>${p}%</b></span>`;
  }
  if(m.loaded === "stopping") return `<span class="pill"><span class="dot warn"></span>${t("卸载中")}</span>`;
  // 崩了的实例还留在列表里等用户重新加载，徽标要说清楚它已经不在跑，
  // 而不是悄悄回到"未加载"，让人以为刚才什么都没发生。
  if(m.loaded === "crashed") return `<span class="pill bad"><span class="dot err"></span>${t("异常退出")}</span>`;
  if(m.err) return `<span class="pill bad">${t("元数据异常")}</span>`;
  return '<span class="muted">—</span>';
}
function capBadges(m){
  let s = "";
  if(m.vision) s += `<span class="badge vis" title="${t("同目录带有视觉投影（mmproj），可以直接输入图片")}">🖼 ${t("视觉")}</span>`;
  if(m.err) s += `<span class="badge bad" title="${esc(m.err)}">${t("异常")}</span>`;
  return s;
}
function starBtn(m){
  const on = !!m.fav;
  return `<button class="star ${on?"on":""}" onclick="toggleFav(dec('${enc(m.path)}'),event)" title="${t("收藏")}">${on?"★":"☆"}</button>`;
}
// 同一份模型可能放在多个目录，后端把它们合成一条并给出全部位置。
function libPaths(m){ return (m.paths && m.paths.length) ? m.paths : [m.path]; }
function selBox(m){
  return `<label class="chk" onclick="event.stopPropagation()"><input type="checkbox"${lib.sel.has(m.path)?" checked":""} onchange="toggleSel(dec('${enc(m.path)}'),this.checked)"></label>`;
}

function modelListHTML(rows){
  const head = `<table><thead><tr>
      <th style="width:26px"><input type="checkbox" title="${t("全选本页")}" ${models.length && models.every(m=>lib.sel.has(m.path))?"checked":""} onchange="selAllPage(this.checked)"></th>
      <th>${t("模型")}</th><th class="mono">${t("架构")}</th><th class="mono">${t("量化")}</th>
      <th class="mono">${t("大小")}</th><th class="mono">${t("上下文")}</th><th>${t("能力")}</th><th>${t("状态")}</th>
      <th style="width:250px">${t("操作")}</th></tr></thead><tbody>`;
  return head + rows.map(m => `<tr>
      <td>${selBox(m)}</td>
      <td><div style="font-weight:600">${starBtn(m)} ${esc(m.name)}${m.conflict?` <span class="badge bad" title="${t("同名的另一个文件：")}${esc(m.conflict)}">${t("重名")}${m.conflict_diff?"·"+t("内容不同"):""}</span>`:""}</div>
          <div class="muted mono" style="font-size:11px">${libPaths(m).map(p=>`<div style="word-break:break-all">${esc(p)}</div>`).join("")}${m.shards>1||m.recent?`<div>${m.shards>1?`${t("分片")} ${m.shard}/${m.shards}`:""}${m.shards>1&&m.recent?" · ":""}${m.recent?`${t("最近使用")} ${fmtAgo(m.recent)}`:""}</div>`:""}</div></td>
      <td class="mono">${esc(m.arch||"—")}</td>
      <td class="mono">${m.quant?`<span class="tag">${esc(m.quant)}</span>`:"—"}</td>
      <td class="mono">${fmtGB(m.size)}</td>
      <td class="mono">${m.ctx?fmtNum(m.ctx):"—"}</td>
      <td>${capBadges(m) || '<span class="muted">—</span>'}</td>
      <td>${statePill(m)}</td>
      <td>${m.loaded && m.loaded !== "crashed"
        ? `<button class="ghost"${(!backendUp||m.loaded==="stopping")?" disabled":""} onclick="stopModel(dec('${enc(m.path)}'))">${m.loaded==="ready"?t("卸载"):m.loaded==="stopping"?t("卸载中"):t("停止")}</button>`
        : `<button class="primary"${backendUp?"":" disabled"} onclick="openLoad(dec('${enc(m.path)}'))">${m.loaded==="crashed"?t("重新加载"):t("加载")}</button>
           <button class="ghost"${backendUp?"":" disabled"} onclick="quickLoad(dec('${enc(m.path)}'))" title="${t("用已保存或推荐参数直接加载，不弹参数面板")}">${t("快速加载")}</button>`}
          <button class="ghost"${backendUp?"":" disabled"} onclick="openModelDetail(dec('${enc(m.path)}'))">${t("详情")}</button></td>
    </tr>`).join("") + "</tbody></table>";
}

function modelGridHTML(rows){
  return '<div class="mgrid">' + rows.map(m => `<div class="mcard ${m.loaded==="ready"?"ready":""} ${lib.sel.has(m.path)?"sel":""}">
      <span class="pick">${selBox(m)}</span>
      <div class="mhead"><div class="nm">${esc(m.name)}</div>${starBtn(m)}</div>
      <div class="badges">
        ${m.quant?`<span class="badge">${esc(m.quant)}</span>`:""}
        ${m.arch?`<span class="badge">${esc(m.arch)}</span>`:""}
        <span class="badge">${fmtGB(m.size)}</span>
        ${m.ctx?`<span class="badge">ctx ${fmtNum(m.ctx)}</span>`:""}
        ${m.vision?`<span class="badge vis" title="${t("同目录带有视觉投影（mmproj），可以直接输入图片")}">🖼 ${t("视觉")}</span>`:""}
        ${m.loaded?`<span class="badge live">${m.loaded==="ready"?t("已加载"):t("加载中")+" "+Math.min(99,Math.max(1,m.progress||1))+"%"}</span>`:""}
        ${m.recent?`<span class="badge">${t("最近使用")} ${fmtAgo(m.recent)}</span>`:""}
        ${m.err?`<span class="badge bad" title="${esc(m.err)}">${t("异常")}</span>`:""}
        ${m.conflict?`<span class="badge bad" title="${t("同名的另一个文件：")}${esc(m.conflict)}">${t("重名")}${m.conflict_diff?"·"+t("内容不同"):""}</span>`:""}
      </div>
      <div class="path" title="${esc(m.path)}">${libPaths(m).map(p=>`<div style="word-break:break-all">${esc(p)}</div>`).join("")}</div>
      <div class="acts">
        ${m.loaded && m.loaded !== "crashed"
          ? `<button class="ghost"${(!backendUp||m.loaded==="stopping")?" disabled":""} onclick="stopModel(dec('${enc(m.path)}'))">${m.loaded==="ready"?t("卸载"):m.loaded==="stopping"?t("卸载中"):t("停止")}</button>`
          : `<button class="primary"${backendUp?"":" disabled"} onclick="openLoad(dec('${enc(m.path)}'))">${m.loaded==="crashed"?t("重新加载"):t("加载")}</button>
             <button class="ghost"${backendUp?"":" disabled"} onclick="quickLoad(dec('${enc(m.path)}'))" title="${t("用已保存或推荐参数直接加载，不弹参数面板")}">${t("快速加载")}</button>`}
        <button class="ghost"${backendUp?"":" disabled"} onclick="openModelDetail(dec('${enc(m.path)}'))">${t("详情")}</button>
      </div>
    </div>`).join("") + "</div>";
}

function renderModels(){
  const wrap = $("#modelWrap");
  if(!wrap) return;
  keepScroll(() => {
    syncModelControls();
    renderModelStats();
    if(!models.length){
      wrap.innerHTML = '<div class="empty">' + (modelDirs.length
        ? t("没有匹配的模型")
        : t("还没有模型目录，先在上面添加一个存放 GGUF 的文件夹")) + '</div>';
      return;
    }
    let html = modelView === "grid" ? modelGridHTML(models) : modelListHTML(models);
    if(lib.hasMore){
      html += '<div class="loadmore"><button class="ghost" onclick="loadLibrary(false)">' +
        t("加载更多（还有 {n} 个）", {n: Math.max(0, lib.total - models.length)}) + '</button></div>';
    }
    wrap.innerHTML = html;
  });
}

// 实例状态变了就回写模型库里的“已加载”徽标；没变不重绘，免得列表一直闪。
let lastLoadedSig = "";
function syncLoadedState(force){
  const sig = instances.map(i => i.model_path + ":" + i.state + ":" + (i.progress||0)).join("|");
  if(!force && sig === lastLoadedSig) return;
  lastLoadedSig = sig;
  const st = {}, pr = {}, ph = {};
  instances.forEach(i => {
    if(i.state === "starting" || i.state === "ready" || i.state === "stopping" || i.state === "crashed"){
      st[i.model_path] = i.state;
      pr[i.model_path] = i.progress || 0;
      ph[i.model_path] = i.phase || "";
    }
  });
  let changed = false;
  models.forEach(m => {
    const ps = libPaths(m);
    const k = ps.find(p => st[p]) || m.path;
    const v = st[k] || "";
    if((m.loaded || "") !== v || (m.progress || 0) !== (pr[k] || 0)){
      m.loaded = v; m.progress = pr[k] || 0; m.phase = ph[k] || "";
      changed = true;
    }
  });
  if(changed) renderModels();
}

// 卸载这个模型对应的实例（模型库里的「卸载」按钮；加载中点它是取消加载）。
async function stopModel(path){
  const m = models.find(x => libPaths(x).includes(path));
  const ps = m ? libPaths(m) : [path];
  // 同一个模型可能同时跑着几份实例，这里一次全停。
  const list = instances.filter(i => ps.includes(i.model_path) && i.state !== "stopped" && i.state !== "crashed");
  if(!list.length){ toast(t("没有找到运行中的实例"), "err"); return; }
  let okN = 0;
  for (const it of list) {
    try {
      await api("/api/instances/" + encodeURIComponent(it.id || it.model), {method:"DELETE", timeout:120000});
      okN++;
    } catch(e){ toast(e.message, "err"); }
  }
  if (okN === 1) toast(list[0].state === "ready" ? t("已卸载") : t("已停止"), "ok");
  else if (okN > 1) toast(t("已停止 {n} 份实例", {n: okN}), "ok");
  refreshInstances();
}

// 用已保存（或本机推荐）的参数一键加载，不弹面板。
// 参数由服务端按 use=quick 自己挑，前端不必先拉一遍参数再回传。
async function quickLoad(path){
  const m = models.find(x => libPaths(x).includes(path));
  if(!m) { toast(t("模型不存在"), "err"); return; }
  const ps = libPaths(m);
  if(instances.some(i => ps.includes(i.model_path) && (i.state === "starting" || i.state === "ready"))){
    toast(t("这个模型已经在运行了"), "err"); return;
  }
  try {
    const r = await api("/api/instances", {method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({model_path: m.path, port: 0, persist: false, use: "quick"}),
      timeout: 300000});
    const src = (r && r.params_source === "saved") ? t("保存的")
              : (r && r.params_source === "preset") ? t("预设的") : t("推荐的");
    toast(t("正在用{src}参数加载…", {src: src}));
    toast(t("已提交加载，等待就绪…"), "ok");
    refreshInstances();
    loadLibrary(true);
  } catch(e){ toast(e.message, "err"); }
}

async function refreshInstances(){
  try {
    const j = await api("/api/instances");
    instances = j.instances || [];
    syncLoadedState();
    const conc = instances.filter(i => i.state==="ready").reduce((a,i)=>a+(i.parallel||0),0);
    st("#sConc", conc || "0");
    st("#sLoaded", instances.filter(i=>i.state==="ready").length);
    st("#instSub", instances.length ? (instances.length + " " + t("个实例")) : "");
    renderInstances();
    renderDash();
    syncModelPage();
    refreshStatus();
  } catch(e) { console.warn(e); }
}

function renderInstances(){ keepScroll(() => {
  // 后端失联时不再展示上一次的实例快照：那份数据只能说明「刚才还在跑」，
  // 拿它当现状会把用户误导成进程还活着。
  if(!backendUp){
    st("#instSub", t("后端无响应"));
    $("#instWrap").innerHTML = '<div class="empty">' + t("与 USE 后端的连接断开，拿不到实例状态；恢复后会自动刷新。") + '</div>';
    return;
  }
  if(!instances.length){ $("#instWrap").innerHTML = '<div class="empty">' + t("还没有加载任何模型") + '</div>'; return; }
  $("#instWrap").innerHTML = '<div class="inst-grid">' + instances.map(i => {
    const dot = i.state==="ready"?"ok":i.state==="starting"?"warn":i.state==="crashed"?"err":"";
    const label = t({starting:"加载中",ready:"运行中",stopping:"卸载中",stopped:"已卸载",crashed:"异常退出"}[i.state]||i.state);
    const up = i.ready_at ? Math.max(0, Math.floor(Date.now()/1000 - i.ready_at)) : 0;
    const pct = Math.min(99, Math.max(1, i.progress || 1));
    const loading = i.state === "starting"
      ? `<div class="bar"><i style="width:${pct}%"></i></div>
         <div class="pgt">${pct}%${i.phase?` · ${phaseText(i.phase)}`:""}</div>`
      : "";
    return `<div class="inst ${i.state}">
      <h3><span class="dot ${dot} ${i.state==='starting'?'warn':''}"></span>${esc(i.id || i.model)}
          <span class="pill">${label}${i.state==="starting"?` ${pct}%`:""}</span></h3>
      <div class="model">${esc(i.model_path)}</div>
      ${loading}
      <div class="meta">
        <span>${t("端口")} ${i.port||"—"}</span><span>PID ${i.pid||"—"}</span>
        <span>${t("上下文")} ${fmtNum(i.context)}（${t("每槽")} ${fmtNum(Math.floor((i.context||0)/(i.parallel||1)))}）</span><span>${t("并行")} ${i.parallel}</span>
        <span>GPU ${esc(i.gpu_layers)}</span><span>${t("运行")} ${i.state==="ready"?fmtDur(up):"—"}</span>
        <span>${t("运行时")} ${esc(i.runtime_backend||"—")}${i.runtime_version?` ${esc(i.runtime_version)}`:""}</span>
      </div>
      ${i.last_error?`<div class="err">${esc(i.last_error)}</div>`:""}
      <div class="actions">
        <button class="ghost" onclick="openLogs(dec('${enc(i.id || i.model)}'))">${t("日志")}</button>
        ${i.state==="stopped"?`<button class="ghost" onclick="removeInst(dec('${enc(i.id || i.model)}'))">${t("移除")}</button>`
          : `<button class="danger" onclick="stopInst(dec('${enc(i.id || i.model)}'))">${i.state==="ready"?t("卸载"):t("停止")}</button>`}
      </div></div>`;
  }).join("") + "</div>";
}); }

async function stopInst(name){
  const inst = instances.find(i => (i.id || i.model) === name);
  const isReady = inst && inst.state === "ready";
  if(!confirm(t(isReady ? "卸载实例 {a}？正在进行的请求会中断。" : "停止实例 {a}？正在进行的请求会中断。", {a: name}))) return;
  try { await api("/api/instances/" + encodeURIComponent(name), {method:"DELETE"}); toast(t(isReady ? "已卸载 " : "已停止 ") + name, "ok"); }
  catch(e){ toast(e.message, "err"); }
  refreshInstances();
}
async function removeInst(name){
  try { await api("/api/instances/" + encodeURIComponent(name), {method:"DELETE"}); refreshInstances(); }
  catch(e){ toast(e.message, "err"); }
}

function modal(html){
  $("#modalRoot").innerHTML = '<div class="overlay" onclick="if(event.target===this)closeModal()">' + html + '</div>';
}
function closeModal(){ $("#modalRoot").innerHTML = ""; }
document.addEventListener("keydown", e => { if(e.key === "Escape") closeModal(); });

let loadCtx = null;
let loadMeta = null;
let loadRts = null;

function fmtParam(v, kind){ return kind === "f2" ? Number(v).toFixed(2) : String(Math.round(Number(v))); }
function syncVal(el){
  const out = el.parentElement.querySelector(".param-val");
  if(out) out.textContent = fmtParam(el.value, el.dataset.fmt || "int");
  updateEstimate();
}
function plabel(forId, main, key, hint){
  return '<label for="' + forId + '"><span class="plabel">' + t(main) +
    (key ? '<code class="pk">' + key + '</code>' : '') + '</span>' +
    (hint ? '<span class="phint">' + esc(hint) + '</span>' : '') + '</label>';
}
function sliderRow(id, main, key, hint, min, max, step, val, kind){
  const v = Math.min(Math.max(Number(val) || 0, Number(min)), Number(max));
  return '<div class="param-row">' + plabel(id, main, key, hint) +
    '<input id="' + id + '" type="range" min="' + min + '" max="' + max + '" step="' + step + '" value="' + v +
    '" data-fmt="' + (kind || "int") + '" oninput="syncVal(this)">' +
    '<span class="param-val">' + fmtParam(v, kind) + '</span></div>';
}
function pickRow(id, main, key, hint, opts, val){
  return '<div class="param-pick">' + plabel(id, main, key, hint) + '<select id="' + id + '">' +
    opts.map(o => '<option value="' + esc(o.v) + '"' + (String(o.v) === String(val) ? ' selected' : '') + '>' + t(o.t) + '</option>').join("") +
    '</select></div>';
}

async function openLoad(path){
  const m = models.find(x => x.path === path);
  if(!m){ toast(t("模型不存在"), "err"); return; }
  loadCtx = m;
  loadMeta = null;
  loadRts = null;
  modal('<div class="modal wide"><div class="modal-head"><h3>' + t("加载模型") + '</h3>' +
    '<span class="pill">' + esc(m.quant || t("未知量化")) + '</span>' +
    '<div class="right"><button class="ghost" onclick="closeModal()">' + t("关闭") + '</button></div></div>' +
    '<div class="modal-body"><div class="hint">' + t("正在读取本机推荐参数…") + '</div></div></div>');
  try {
    loadMeta = await api("/api/models/params?path=" + encodeURIComponent(m.path));
  } catch(e) {
    console.warn(e);
    loadMeta = { recommend:{}, saved:null, hardware:{} };
  }
  // 运行时列表：加载时可以单独给这一份实例挑后端，默认跟随全局。
  try { loadRts = await api("/api/runtimes"); } catch(e){ loadRts = {runtimes:[], current:{}}; }
  renderLoadForm();
}

function renderLoadForm(){
  const m = loadCtx;
  const meta = loadMeta || {};
  const rec = meta.recommend || {};
  const saved = meta.saved || null;
  const hw = meta.hardware || {};
  const pick = (k, d) => {
    if(saved && saved[k] !== undefined && saved[k] !== null) return saved[k];
    if(rec[k] !== undefined && rec[k] !== null) return rec[k];
    return d;
  };
  const presetNames = (meta.preset_names || []);
  const curPreset = meta._preset || "";
  const ctxMax = Math.max(2048, Math.min(131072, m.ctx || 32768));
  const gpuVal = String(pick("gpu_layers", "auto"));
  const isCustom = /^\d+$/.test(gpuVal);
  const hwText = (hw.gpus && hw.gpus.length)
    ? hw.gpus.map(g => g.name + " " + Math.round(g.vram_total_mb/1024) + "G（" + t("可用") + " " + Math.round(g.vram_free_mb/1024) + "G）").join(" · ")
    : (hw.note || t("没有检测到显卡信息，按保守值推荐"));
  const recText = t("按本机环境推荐：上下文 {c}、并行 {p}、批 {b}/{ub}、{g}", {
    c: fmtNum(rec.context || 0), p: rec.parallel || 1, b: rec.batch || 0, ub: rec.ubatch || 0,
    g: rec.gpu_layers === "max" ? t("全部层卸载到 GPU") : t("交给运行时判断")
  });

  const html = '<div class="modal wide">' +
    '<div class="modal-head"><h3>' + t("加载模型") + '</h3>' +
      '<span class="pill">' + esc(m.quant || t("未知量化")) + '</span>' +
      (saved ? '<span class="badge-rec">' + t("已带出保存的参数") + '</span>' : '') +
      '<div class="right">' +
        '<button class="ghost" onclick="resetParams()">' + t("恢复推荐值") + '</button>' +
        (saved ? '<button class="ghost" onclick="clearSaved()">' + t("清除保存") + '</button>' : '') +
        '<button class="ghost" onclick="closeModal()">' + t("关闭") + '</button>' +
      '</div></div>' +
    '<div class="modal-body">' +
      libPaths(m).map(p => '<div class="hint mono" style="word-break:break-all">' + esc(p) + '</div>').join("") +
      '<div class="hint">' + esc(hwText) + ' · ' + esc(recText) + '</div>' +

      '<div class="pgroup"><h4>' + t("参数预设") + q("同一个模型可以存多套，切换即用") + '</h4>' +
        '<div class="param-pick">' + plabel("f_preset", "套用预设", "", "") +
          '<select id="f_preset" onchange="applyPreset(this.value)">' +
            '<option value=""' + (curPreset ? '' : ' selected') + '>' + t("默认（点加载时用的那套）") + '</option>' +
            presetNames.map(n => '<option value="' + esc(n) + '"' + (n === curPreset ? ' selected' : '') + '>' + esc(n) + '</option>').join("") +
          '</select></div>' +
        '<div class="param-pick">' + plabel("f_pname", "另存为", "", "") +
          '<span class="pn-btns"><input id="f_pname" placeholder="' + t("新预设名字，留空则不另存") + '">' +
          '<button class="ghost" onclick="savePreset()">' + t("存为预设") + '</button>' +
          (presetNames.length ? '<button class="ghost" onclick="delPreset()">' + t("删除所选") + '</button>' : '') +
          '</span></div></div>' +

      '<details class="pgroup adv"><summary>' + t("高级：端口与运行时") + '</summary>' +
        '<div class="grid2">' +
        '<div class="field"><label>' + t("实例端口") + q("留空由系统挑一个空闲端口") + '</label><input id="f_port" type="number" placeholder="' + t("留空自动分配") + '"></div>' +
        '<div class="param-pick"><label for="f_runtime"><span class="plabel">' + t("运行时") + q("只影响这一份实例，不选则跟随全局默认", true) + '</span></label>' +
          '<select id="f_runtime">' + runtimeOptions() + '</select></div>' +
        '</div>' +
      '</details>' +

      '<div class="pgroup"><h4>' + t("显存与批处理") + '</h4>' +
        sliderRow("f_ctx", "总上下文长度", "-c",
          t("按并行数均分") + (m.ctx ? " · " + t("模型上限 {n}", {n: fmtNum(m.ctx)}) : ""),
          1024, ctxMax, 1024, pick("context", 8192), "int") +
        sliderRow("f_par", "并行数", "-np", t("同一模型同时处理几个请求"), 1, 16, 1, pick("parallel", 1), "int") +
        sliderRow("f_batch", "批大小", "-b", t("prompt 一次处理的 token 数"), 64, 4096, 64, pick("batch", 512), "int") +
        sliderRow("f_ubatch", "物理批上限", "-ub", t("实际显存批次"), 32, 2048, 32, pick("ubatch", 128), "int") +
        '<div class="param-pick">' + plabel("f_gpu", "GPU 层", "-ngl", "") +
          '<select id="f_gpu" onchange="toggleNgl()">' +
            '<option value="auto"' + (gpuVal === "auto" ? ' selected' : '') + '>' + t("auto（运行时决定）") + '</option>' +
            '<option value="max"' + (gpuVal === "max" ? ' selected' : '') + '>' + t("max（全部卸载到 GPU）") + '</option>' +
            '<option value="custom"' + (isCustom ? ' selected' : '') + '>' + t("指定层数") + '</option>' +
          '</select></div>' +
        '<div class="param-pick" id="nglWrap"' + (isCustom ? '' : ' style="display:none"') + '>' +
          plabel("f_ngl", "卸载层数", "-ngl", "") +
          '<input id="f_ngl" type="number" min="0" max="999" value="' + (isCustom ? esc(gpuVal) : "99") + '"></div>' +
        pickRow("f_fa", "Flash Attention", "-fa", "", [{v:"auto",t:"auto（运行时决定）"},{v:"on",t:"开启"},{v:"off",t:"关闭"}], pick("flash_attn", "auto")) +
        pickRow("f_ck", "KV 缓存类型 · K", "--cache-type-k", "", [{v:"f16",t:"f16（默认）"},{v:"q8_0",t:"q8_0（省一半显存）"},{v:"q4_0",t:"q4_0（最省）"},{v:"bf16",t:"bf16"}], pick("cache_type_k", "f16")) +
        pickRow("f_cv", "KV 缓存类型 · V", "--cache-type-v", "", [{v:"f16",t:"f16（默认）"},{v:"q8_0",t:"q8_0（省一半显存）"},{v:"q4_0",t:"q4_0（最省）"},{v:"bf16",t:"bf16"}], pick("cache_type_v", "f16")) +
      '</div>' +

      '<div class="pgroup"><h4>' + t("采样") + '</h4>' +
        sliderRow("f_temp", "温度", "--temp", "", 0, 2, 0.05, pick("temperature", 0.7), "f2") +
        sliderRow("f_topp", "top-p", "--top-p", "", 0, 1, 0.01, pick("top_p", 0.9), "f2") +
        sliderRow("f_topk", "top-k", "--top-k", "", 0, 100, 1, pick("top_k", 40), "int") +
        sliderRow("f_minp", "min-p", "--min-p", "", 0, 1, 0.01, pick("min_p", 0.05), "f2") +
        sliderRow("f_rep", "重复惩罚", "--repeat-penalty", "", 0.8, 2, 0.01, pick("repeat_penalty", 1.1), "f2") +
        '<div class="param-pick">' + plabel("f_seed", "随机种子", "--seed", t("-1 表示随机")) +
          '<input id="f_seed" type="number" value="' + (pick("seed", -1)) + '"></div>' +
      '</div>' +

      '<div class="pgroup"><h4>' + t("多模态") + '</h4>' +
        '<div class="param-pick">' + plabel("f_mmproj", "视觉投影", "--mmproj", "") +
          '<input id="f_mmproj" type="text" value="' + esc(pick("mmproj", "")) + '" placeholder="' + t("留空表示纯文本模型") + '"></div>' +
      '</div>' +

      '<div class="pgroup"><h4>' + t("扩展参数") + q("含空格的参数请用引号包起来") + '</h4>' +
        '<textarea id="f_extra" rows="2" placeholder="--jinja --rope-scaling linear --rope-freq-scale 0.5">' + esc(pick("extra_args", "")) + '</textarea>' +
      '</div>' +

      '<label class="persist-row">' +
        '<input type="checkbox" id="f_persist"> ' + t("覆盖这个模型的默认参数") + q("不勾选则这组参数只作用于本次实例") + '</label>' +
      '<div class="hint" id="estimate"></div>' +
    '</div>' +
    '<div class="modal-foot"><button class="ghost" onclick="closeModal()">' + t("取消") + '</button>' +
      '<button class="primary" onclick="doLoad()">' + t("开始加载") + '</button></div></div>';
  modal(html);
  updateEstimate();
}

function toggleNgl(){
  const sel = $("#f_gpu"), wrap = $("#nglWrap");
  if(sel && wrap) wrap.style.display = sel.value === "custom" ? "" : "none";
}

// 加载弹层里的运行时下拉。空值＝跟随全局默认，其余列出所有可用运行时。
function runtimeOptions(){
  const rts = (loadRts && loadRts.runtimes) || [];
  const cur = (loadRts && loadRts.current) || {};
  const tail = cur.name ? "（" + cur.name + " · " + (cur.backend || "") + "）" : "";
  return '<option value="">' + esc(t("跟随全局默认") + tail) + '</option>' +
    rts.filter(r => r.ok).map(r => '<option value="' + esc(r.path) + '">' +
      esc(r.name + " · " + (r.backend || "") + (r.version ? " " + r.version : "")) + '</option>').join("");
}

// 把一整套参数填进表单。预设、推荐值、恢复默认都走这里，避免三份重复代码。
function applyParams(p){
  if(!p) return;
  const set = (id, v) => { const el = $(id); if(el && v !== undefined && v !== null) { el.value = v; if(el.type === "range") syncVal(el); } };
  set("#f_ctx", p.context); set("#f_par", p.parallel); set("#f_batch", p.batch); set("#f_ubatch", p.ubatch);
  // 老参数或手写参数可能没填这几项，空值会把下拉设成空白，统一回落成默认项。
  set("#f_fa", p.flash_attn || "auto"); set("#f_ck", p.cache_type_k || "f16"); set("#f_cv", p.cache_type_v || "f16");
  set("#f_temp", p.temperature); set("#f_topp", p.top_p); set("#f_topk", p.top_k);
  set("#f_minp", p.min_p); set("#f_rep", p.repeat_penalty); set("#f_seed", p.seed);
  set("#f_mmproj", p.mmproj); set("#f_extra", p.extra_args);
  if($("#f_gpu")){
    const g = String(p.gpu_layers || "auto");
    const isNum = /^\d+$/.test(g);
    $("#f_gpu").value = isNum ? "custom" : g;
    if(isNum && $("#f_ngl")) $("#f_ngl").value = g;
    toggleNgl();
  }
  updateEstimate();
}

function resetParams(){
  if(!loadMeta) return;
  applyParams(loadMeta.recommend || {});
  if($("#f_preset")) $("#f_preset").value = "";
  loadMeta._preset = "";
  toast(t("已恢复推荐值"), "ok");
}

// 选中预设即套用；选「默认」时回落到已保存的默认套或推荐值。
function applyPreset(name){
  if(!loadMeta) return;
  loadMeta._preset = name || "";
  if(!name){
    applyParams(loadMeta.saved || loadMeta.recommend || {});
    toast(t("已切回默认参数"), "ok");
    return;
  }
  const p = (loadMeta.presets || {})[name];
  if(!p) return;
  applyParams(p);
  toast(t("已套用预设 {n}", {n: name}), "ok");
}

function collectParams(){
  const gpuSel = $("#f_gpu").value;
  const num = (id, d) => { const v = parseFloat($("#" + id).value); return isNaN(v) ? d : v; };
  return {
    context: num("f_ctx", 8192),
    gpu_layers: gpuSel === "custom" ? ($("#f_ngl").value || "99") : gpuSel,
    parallel: num("f_par", 1),
    batch: num("f_batch", 512),
    ubatch: num("f_ubatch", 128),
    flash_attn: $("#f_fa").value,
    cache_type_k: $("#f_ck").value,
    cache_type_v: $("#f_cv").value,
    temperature: num("f_temp", 0.7),
    top_p: num("f_topp", 0.9),
    top_k: num("f_topk", 40),
    min_p: num("f_minp", 0.05),
    repeat_penalty: num("f_rep", 1.1),
    seed: num("f_seed", -1),
    mmproj: $("#f_mmproj").value.trim(),
    extra_args: $("#f_extra").value.trim()
  };
}

async function savePreset(){
  if(!loadCtx) return;
  const name = (($("#f_pname") && $("#f_pname").value.trim()) || "");
  if(!name){ toast(t("先填一个预设名字"), "err"); return; }
  try {
    const r = await api("/api/models/params", {method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({path: loadCtx.path, name: name, params: collectParams()})});
    if(loadMeta){
      loadMeta.presets = r.presets || {};
      loadMeta.preset_names = r.preset_names || [];
      loadMeta._preset = name;
    }
    renderLoadForm();
    toast(t("已保存预设 {n}", {n: name}), "ok");
  } catch(e){ toast(e.message, "err"); }
}

async function delPreset(){
  if(!loadCtx) return;
  const sel = $("#f_preset");
  const name = sel && sel.value;
  if(!name){ toast(t("先在上面的下拉里选中要删除的预设"), "err"); return; }
  if(!confirm(t("删除预设 {n}？", {n: name}))) return;
  try {
    const r = await api("/api/models/params", {method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({path: loadCtx.path, name: name, params: null})});
    if(loadMeta){
      loadMeta.presets = r.presets || {};
      loadMeta.preset_names = r.preset_names || [];
      loadMeta._preset = "";
    }
    renderLoadForm();
    toast(t("已删除预设 {n}", {n: name}), "ok");
  } catch(e){ toast(e.message, "err"); }
}

async function clearSaved(){
  if(!loadCtx) return;
  try {
    await api("/api/models/params", {method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({path: loadCtx.path, params: null})});
    if(loadMeta) loadMeta.saved = null;
    renderLoadForm();
    toast(t("已清除保存的参数"), "ok");
  } catch(e){ toast(e.message, "err"); }
}

function updateEstimate(){
  if(!loadCtx) return;
  const el = $("#estimate");
  if(!el) return;
  const ctx = parseInt($("#f_ctx").value || "0", 10);
  const par = parseInt($("#f_par").value || "1", 10);
  const kv = (loadCtx.blocks && ctx) ? (2*loadCtx.blocks*2048*2*ctx)/1073741824 : 0;
  const total = (loadCtx.size||0)/1073741824 + kv;
  const per = par > 0 ? Math.floor(ctx/par) : ctx;
  el.innerHTML = t("权重 {w}", {w: fmtGB(loadCtx.size)}) +
    (loadCtx.blocks ? t(" + KV 约 {kv} GB（粗估，按 {n} 层 × 2K 维度）", {kv: kv.toFixed(2), n: loadCtx.blocks}) : t(" + KV 未知（缺 block_count）")) +
    t(" ≈ <b>{gb} GB</b>；每个并行槽可分到 <b>{per}</b> tokens 上下文", {gb: total.toFixed(2), per: fmtNum(per)});
}

async function doLoad(){
  if(!loadCtx) return;
  const p = collectParams();
  const pname = (($("#f_pname") && $("#f_pname").value.trim()) || "");
  const persist = !!($("#f_persist") && $("#f_persist").checked);
  try {
    // 填了预设名就先存成命名预设；这时不再覆盖默认套，避免两处同时写。
    if(pname){
      await api("/api/models/params", {method:"POST", headers:{"Content-Type":"application/json"},
        body: JSON.stringify({path: loadCtx.path, name: pname, params: p})});
    }
    const body = Object.assign({
      model_path: loadCtx.path,
      port: parseInt($("#f_port").value || "0", 10) || 0,
      // 勾了「覆盖这个模型的默认参数」才落盘；默认不勾，这组参数只作用于本次实例。
      persist: persist && !pname,
      runtime_path: ($("#f_runtime") && $("#f_runtime").value) || ""
    }, p);
    const r = await api("/api/instances", {method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify(body), timeout:300000});
    closeModal();
    toast(r && r.params_error ? t("已提交加载，但参数没保存：{e}", {e: r.params_error}) : t("已提交加载，等待就绪…"), r && r.params_error ? "err" : "ok");
    refreshInstances();
    loadLibrary(true);
  } catch(e){ toast(e.message, "err"); }
}

async function openLogs(name){
  modal(`<div class="modal wide"><div class="modal-head"><h3>${t("日志")} · ${esc(name)}</h3>
      <div class="right"><button class="ghost" onclick="closeModal()">${t("关闭")}</button></div></div>
    <div class="modal-body"><pre class="logs" id="logBox">${t("读取中…")}</pre></div></div>`);
  const pull = async () => {
    try {
      const j = await api("/api/instances/" + encodeURIComponent(name) + "/logs?lines=400");
      const box = $("#logBox");
      if(box){ box.textContent = (j.lines||[]).join("\n") || t("（暂无日志）"); box.scrollTop = box.scrollHeight; }
    } catch(e){ const box = $("#logBox"); if(box) box.textContent = e.message; }
  };
  await pull();
  const timer = setInterval(() => { if(!$("#logBox")) { clearInterval(timer); return; } pull(); }, 2000);
}

// 详情改到独立页（#model/<路径>）：弹窗里塞不下预设和参数对比，也留不下深链。
function openModelDetail(path){
  renderModelPage(path);
  showView("model");
}

let mdlPath = "";
// 详情页上一次渲染时的实例状态，用来判断"状态真的变了没有"，
// 免得每轮轮询都整页重绘闪一下。
let mdlLive = "";

// 详情页跟着实例轮询走：状态或进度一变就重绘一次，滚动位置保持不动。
function syncModelPage(){
  if(!mdlPath || !$("#mdlBody")) return;
  const inst = (instances || []).find(i => i.model_path === mdlPath);
  // 断线本身也是一次状态变化：旧快照不能继续当成"正在跑"来渲染。
  const live = (backendUp ? "up" : "down") + ":" + (inst ? inst.state : "") + ":" + Math.min(99, Math.max(1, (inst ? inst.progress : 0) || 1));
  if(live === mdlLive) return;
  mdlLive = live;
  const y = window.scrollY;
  renderModelPage(mdlPath).then(() => window.scrollTo(0, y)).catch(() => {});
}

function fmtAgo(sec){
  if(!sec) return t("从未加载");
  const d = Math.floor(Date.now()/1000 - sec);
  if(d < 60) return t("刚刚");
  if(d < 3600) return t("{n} 分钟前", {n: Math.floor(d/60)});
  if(d < 86400) return t("{n} 小时前", {n: Math.floor(d/3600)});
  if(d < 2592000) return t("{n} 天前", {n: Math.floor(d/86400)});
  return new Date(sec*1000).toLocaleDateString(LOCALE[LANG] || "zh-CN");
}

async function renderModelPage(path){
  mdlPath = path;
  const body = $("#mdlBody");
  if(!body) return;
  body.innerHTML = '<div class="empty">' + t("读取中…") + '</div>';
  let one = null, meta = {}, prm = {};
  try {
    one = await api("/api/models/one?path=" + encodeURIComponent(path));
  } catch(e){
    // 断线时不要把 fetch 的原始报错糊在页面上：说清楚"拿不到"就够了。
    body.innerHTML = '<div class="empty">' + esc(backendUp ? e.message : t("与 USE 后端的连接断开，拿不到实例状态；恢复后会自动刷新。")) + '</div>';
    st("#mdlSub", backendUp ? "" : t("状态未知"));
    return;
  }
  try { meta = await api("/api/models/detail?path=" + encodeURIComponent(path)); } catch(e){}
  try { prm = await api("/api/models/params?path=" + encodeURIComponent(path)); } catch(e){}

  const name = one.name || String(path).split(/[\\/]/).pop();
  // 状态以实例列表为准：它是 700ms/2s 轮询来的，比本页进来时取的那份新。
  // 同一个文件可能同时有几份实例，页面状态按"最好的一份"算：就绪优先。
  const insts = (instances || []).filter(i => i.model_path === path && i.state !== "stopped");
  const inst = insts.find(i => i.state === "ready") || insts[0] || null;
  const liveState = inst ? inst.state : (one.loaded || "");
  const livePct = Math.min(99, Math.max(1, (inst ? inst.progress : one.progress) || 1));
  const livePhase = inst ? inst.phase : one.phase;
  mdlLive = (backendUp ? "up" : "down") + ":" + liveState + ":" + livePct;
  st("#mdlTitle", name);
  $("#mdlSub").textContent = !backendUp ? t("状态未知")
    : liveState === "ready" ? t("已加载，正在运行")
    : liveState === "starting" ? t("加载中") + " " + livePct + "%"
    : liveState === "stopping" ? t("卸载中")
    : liveState === "crashed" ? t("异常退出") + (inst && inst.last_error ? " · " + inst.last_error : "")
    : t("未加载");

  const saved = prm.saved || null;
  const rec = prm.recommend || {};
  const presets = prm.presets || {};
  const presetNames = prm.preset_names || [];
  const spec = (k, v) => `<div class="spec"><i>${esc(k)}</i><b class="mono">${esc(v ?? "—")}</b></div>`;

  const head = `
    <div class="mdl-head">
      <div class="mdl-name">${esc(name)}
        <button class="star ${one.fav?"on":""}" onclick="toggleFav(dec('${enc(path)}'),event);setTimeout(()=>renderModelPage(dec('${enc(path)}')),300)" title="${t("收藏")}">${one.fav?"★":"☆"}</button>
      </div>
      <div class="mdl-badges">
        ${one.quant?`<span class="tag">${esc(one.quant)}</span>`:""}
        ${one.arch?`<span class="badge">${esc(one.arch)}</span>`:""}
        ${one.vision?`<span class="badge vis">🖼 ${t("视觉")}</span>`:""}
        ${one.shards>1?`<span class="badge">${t("分片 {a}/{b}",{a:one.shard,b:one.shards})}</span>`:""}
        ${one.err?`<span class="badge bad">${esc(one.err)}</span>`:""}
      </div>
      <div class="mdl-path mono">${esc(path)}</div>
      ${liveState==="starting"?`<div class="bar"><i style="width:${livePct}%"></i></div>
        <div class="pgt">${livePct}%${livePhase?` · ${phaseText(livePhase)}`:""}</div>`:""}
      <div class="mdl-acts">
        ${liveState && liveState !== "crashed"
          ? `<button class="ghost"${backendUp?"":" disabled"} onclick="stopModel(dec('${enc(path)}')).then(()=>setTimeout(()=>renderModelPage(dec('${enc(path)}')),600))">${liveState==="ready"?t("卸载"):t("停止")}</button>
             <button class="primary"${backendUp?"":" disabled"} onclick="openLoad(dec('${enc(path)}'))">${t("再加载一份")}</button>
             ${inst?`<button class="ghost" onclick="openLogs(dec('${enc(inst.id || inst.model)}'))">${t("日志")}</button>`:""}`
          : `<button class="primary"${backendUp?"":" disabled"} onclick="openLoad(dec('${enc(path)}'))">${liveState==="crashed"?t("重新加载"):t("加载")}</button>
             <button class="ghost"${backendUp?"":" disabled"} onclick="quickLoad(dec('${enc(path)}'))">${t("快速加载")}</button>
             ${inst?`<button class="ghost" onclick="openLogs(dec('${enc(inst.id || inst.model)}'))">${t("日志")}</button>`:""}`}
      </div>
    </div>`;

  const specs = `
    <div class="mdl-block"><h4>${t("模型信息")}</h4>
      <div class="specs">
        ${spec(t("大小"), one.size ? fmtGB(one.size) : "—")}
        ${spec(t("上下文上限"), one.ctx ? fmtNum(one.ctx) : "—")}
        ${spec(t("量化"), one.quant || "—")}
        ${spec(t("架构"), one.arch || "—")}
        ${spec(t("层数"), meta.BlockCount || "—")}
        ${spec(t("嵌入维度"), meta.EmbedSize || "—")}
        ${spec(t("词表"), meta.VocabSize ? fmtNum(meta.VocabSize) : "—")}
        ${spec(t("专家数"), meta.ExpertCount || "—")}
        ${spec(t("最近使用"), fmtAgo(one.recent))}
      </div>
    </div>`;

  const stateText = s => t({starting:"加载中",ready:"运行中",stopping:"卸载中",stopped:"已卸载",crashed:"异常退出"}[s] || s);
  const instTable = insts.length ? `
    <div class="mdl-block"><h4>${t("运行中的实例")}${q("同一个模型可以同时加载多份，请求里把 model 填成实例 ID 就能指定其中一份")}</h4>
      <table class="preset-tbl"><thead><tr>
        <th>${t("实例")}</th><th>${t("状态")}</th><th class="mono">${t("端口")}</th>
        <th class="mono">${t("上下文 / 并行")}</th><th>${t("运行时")}</th><th style="width:160px">${t("操作")}</th></tr></thead><tbody>
        ${insts.map(it => `<tr>
          <td class="mono">${esc(it.id || it.model)}</td>
          <td>${stateText(it.state)}${it.state==="starting"?` ${Math.min(99,Math.max(1,it.progress||1))}%`:""}</td>
          <td class="mono">${it.port||"—"}</td>
          <td class="mono">${fmtNum(it.context)} / ${it.parallel||1}</td>
          <td class="mono">${esc(it.runtime_backend||"—")}${it.runtime_version?" "+esc(it.runtime_version):""}</td>
          <td><button class="ghost sm" onclick="openLogs(dec('${enc(it.id || it.model)}'))">${t("日志")}</button>
              <button class="ghost sm" onclick="stopInst(dec('${enc(it.id || it.model)}')).then(()=>setTimeout(()=>renderModelPage(dec('${enc(path)}')),600))">${t("卸载")}</button></td>
        </tr>`).join("")}
      </tbody></table>
    </div>` : "";

  const rows = [];
  if(saved) rows.push({name:"", p:saved, def:true});
  presetNames.forEach(n => { if(presets[n]) rows.push({name:n, p:presets[n], def:false}); });
  const kvTxt = p => [p.cache_type_k || "f16", p.cache_type_v || "f16"].filter((v,i,a)=>a.indexOf(v)===i).join(" / ");
  const presetHTML = `
    <div class="mdl-block"><h4>${t("参数预设")}${q("同一个模型可以存多套，切到哪套就用哪套加载")}</h4>
      ${rows.length ? `<table class="preset-tbl"><thead><tr>
        <th>${t("名称")}</th><th class="mono">ctx</th><th class="mono">${t("批")}</th>
        <th class="mono">KV</th><th class="mono">${t("GPU 层")}</th><th style="width:170px">${t("操作")}</th></tr></thead><tbody>
        ${rows.map(r => `<tr>
          <td>${r.def?`<span class="muted">${t("默认（保存的那套）")}</span>`:esc(r.name)}</td>
          <td class="mono">${r.p.context?fmtNum(r.p.context):"—"}</td>
          <td class="mono">${r.p.batch||0}/${r.p.ubatch||0}</td>
          <td class="mono">${esc(kvTxt(r.p))}</td>
          <td class="mono">${esc(r.p.gpu_layers ?? "auto")}</td>
          <td><button class="ghost sm" onclick="loadWithPreset(dec('${enc(path)}'), ${r.def ? "''" : `dec('${enc(r.name)}')`})">${t("用它加载")}</button>
              ${r.def?"":`<button class="ghost sm" onclick="delPresetAt(dec('${enc(path)}'), dec('${enc(r.name)}'))">${t("删除")}</button>`}</td>
        </tr>`).join("")}
      </tbody></table>` : `<div class="empty">${t("还没有存过参数，点「加载」调好参数后另存为预设")}</div>`}
      <div class="hint">${t("推荐值：上下文 {c}、并行 {p}、批 {b}/{ub}", {c: fmtNum(rec.context||0), p: rec.parallel||1, b: rec.batch||0, ub: rec.ubatch||0})}</div>
    </div>`;

  body.innerHTML = `<div class="mdl">${head}${instTable}${specs}${presetHTML}</div>`;
  // 详情页底部留给插件：没有插件声明这一块时这里什么都不做，DOM 与之前一致。
  renderModelSlots(path);
}

/* ---------- 插件插槽 ----------
   插件往已有页面里插一块，平台决定排版。平台只认两件事：清单里的声明，
   和插件自己声明过的动作。没有插件声明时，两处都不建任何节点。 */

const SLOT_MAX = {"dashboard.card": 3, "model.section": 4};
const slotCache = new Map();

// slotDecls 按位置收集声明：每个插件在一个位置有几块上限，全局再封一次顶。
function slotDecls(slot){
  const per = slot === "dashboard.card" ? 1 : 2;
  const cap = SLOT_MAX[slot] || 0;
  const out = [];
  for(const s of (hubSources || [])){
    if(!s || !s.loaded || s.error) continue;
    let n = 0;
    for(const c of (s.contributes || [])){
      if(!c || c.slot !== slot || n >= per) continue;
      out.push({src: s, c});
      n++;
      if(out.length >= cap) return out;
    }
  }
  return out;
}

function slotSig(list){
  return list.map(d => [d.src.id, d.c.type, d.c.title, d.c.unit || "", (d.c.items || []).join(",")].join(":")).join("|");
}

// slotCall 只管一次调用：3 秒到点就放弃。这里刻意不走 api()——
// 一次插槽超时不该被当成「后端连不上」，也不该在界面上弹任何东西。
async function slotCall(id, body){
  const ctl = new AbortController();
  const timer = setTimeout(() => ctl.abort(), 3000);
  try {
    const r = await fetch("/api/hub/plugins/" + encodeURIComponent(id) + "/op", {
      method: "POST", headers: {"Content-Type": "application/json"},
      body: JSON.stringify(body), cache: "no-store", signal: ctl.signal
    });
    let j = {};
    try { j = await r.json(); } catch(e){}
    if(!r.ok) throw new Error(j.error || ("HTTP " + r.status));
    return j;
  } finally { clearTimeout(timer); }
}

// slotFetch 取一份插槽数据：10 秒内同样的对象直接用上次的结果，
// 免得 6 秒轮询把同一份数据反复拉。
async function slotFetch(d, ctx){
  const key = [d.src.id, d.c.op, d.c.slot, ctx.model || "", ctx.instance || ""].join("|");
  const hit = slotCache.get(key);
  if(hit && Date.now() - hit.at < 10000) return hit;
  let rec;
  const args = {op: d.c.op, slot: d.c.slot};
  // 对象由平台注入：模型与实例都取当前页面正在看的那个，插件没有别的选择。
  if(ctx.model) args.model = ctx.model;
  if(ctx.instance) args.instance = ctx.instance;
  try {
    const j = await slotCall(d.src.id, args);
    rec = {at: Date.now(), data: (j && j.data) || {}};
  } catch(e){
    rec = {at: Date.now(), err: (e && e.message) || t("不可用")};
  }
  slotCache.set(key, rec);
  // 缓存只留 10 秒内有用的条目：模型看得多也不会一直涨。
  if(slotCache.size > 64){
    for(const [k, v] of slotCache){ if(Date.now() - v.at > 10000) slotCache.delete(k); }
  }
  return rec;
}

// slotText 把插件返回的值变成一行字：缺失给「—」，别的按纯文本。
function slotText(v){
  if(v === undefined || v === null || v === "") return "—";
  if(typeof v === "object") return Array.isArray(v) ? v.join(" · ") : "—";
  return String(v);
}

function slotCardEl(d, key){
  const root = document.createElement("div");
  root.className = "stat";
  root.dataset.slot = key;
  const k = document.createElement("div"); k.className = "k"; k.textContent = d.c.title;
  const v = document.createElement("div"); v.className = "v"; v.textContent = "—";
  const s = document.createElement("div"); s.className = "s";
  root.append(k, v, s);
  return {root, v, s};
}

function paintMetric(n, d, rec){
  n.v.classList.remove("na");
  if(rec.err){
    n.v.textContent = t("不可用");
    n.v.classList.add("na");
    n.s.textContent = "";
    return;
  }
  n.v.textContent = slotText((rec.data || {})[d.c.field]);
  n.s.textContent = d.c.unit || "";
}

function slotBlockEl(d, key){
  const root = document.createElement("div");
  root.className = "mdl-block";
  root.dataset.slot = key;
  const h = document.createElement("h4"); h.textContent = d.c.title;
  const body = document.createElement("div");
  root.append(h, body);
  return {root, body};
}

function paintSection(n, d, rec){
  const box = n.body;
  box.textContent = "";
  if(rec.err){
    const p = document.createElement("div");
    p.className = "slot-na";
    p.textContent = t("不可用");
    box.appendChild(p);
    return;
  }
  const data = rec.data || {};
  if(d.c.type === "kv"){
    const grid = document.createElement("div");
    grid.className = "specs";
    (d.c.items || []).forEach(item => {
      const row = document.createElement("div"); row.className = "spec";
      const i = document.createElement("i"); i.textContent = item;
      const b = document.createElement("b"); b.className = "mono"; b.textContent = slotText(data[item]);
      row.append(i, b);
      grid.appendChild(row);
    });
    box.appendChild(grid);
    return;
  }
  // text：整段原文，保留换行，按纯文本放进 DOM。
  const p = document.createElement("div");
  p.className = "slot-txt";
  p.textContent = slotText(data.text ?? data.value);
  box.appendChild(p);
}

async function renderDashSlots(){
  const box = document.querySelector("#page-dash .stats");
  if(!box) return;
  const list = slotDecls("dashboard.card");
  const sig = slotSig(list);
  if(box.dataset.slotSig !== sig){
    // 声明变了（装/删/改插件）才重排；只是数据变了就原地改字，避免每 6 秒抖一下。
    box.querySelectorAll("[data-slot]").forEach(el => el.remove());
    box.dataset.slotSig = sig;
  }
  if(!list.length) return;
  const nodes = list.map((d, i) => {
    const key = "dash-" + i;
    let n = box.querySelector('[data-slot="' + key + '"]');
    if(!n || !n._slot){
      const made = slotCardEl(d, key);
      made.root._slot = made;
      box.appendChild(made.root);
      n = made.root;
    }
    return {d, n: n._slot};
  });
  // 并发取，各自 3 秒：一个插件慢不该拖住别的块。
  await Promise.all(nodes.map(({d, n}) => slotFetch(d, {}).then(rec => paintMetric(n, d, rec))));
}

async function renderModelSlots(path){
  const box = document.querySelector("#mdlBody .mdl");
  if(!box) return;
  const list = slotDecls("model.section");
  const sig = slotSig(list);
  if(box.dataset.slotSig !== sig){
    box.querySelectorAll("[data-slot]").forEach(el => el.remove());
    box.dataset.slotSig = sig;
  }
  if(!list.length) return;
  const inst = (instances || []).find(i => i.model_path === path && i.state === "ready")
            || (instances || []).find(i => i.model_path === path) || null;
  const ctx = {model: path};
  if(inst) ctx.instance = inst.id || inst.model || "";
  const nodes = list.map((d, i) => {
    const key = "mdl-" + i;
    let n = box.querySelector('[data-slot="' + key + '"]');
    if(!n || !n._slot){
      const made = slotBlockEl(d, key);
      made.root._slot = made;
      box.appendChild(made.root);
      n = made.root;
    }
    return {d, n: n._slot};
  });
  await Promise.all(nodes.map(({d, n}) => slotFetch(d, ctx).then(rec => paintSection(n, d, rec))));
}

// refreshSlots 跟着 6 秒轮询走，且只拉当前这一页用得上的插槽。
function refreshSlots(){
  const page = document.querySelector(".page.active");
  if(!page) return;
  if(page.id === "page-dash") renderDashSlots();
  else if(page.id === "page-model" && mdlPath) renderModelSlots(mdlPath);
}

async function loadWithPreset(path, name){
  try {
    // 同一个模型换预设，本质是换参数重载：先把旧的停掉，不然端口和显存都占着。
    if((instances || []).some(i => i.model_path === path)){
      await stopModel(path);
      await new Promise(r => setTimeout(r, 600));
    }
    toast(name ? t("正在用预设 {n} 加载…", {n: name}) : t("正在用默认参数加载…"));
    await api("/api/instances", {method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({model_path: path, port:0, persist:false, preset: name || "", use: name ? "" : "quick"}),
      timeout: 300000});
    toast(t("已提交加载，等待就绪…"), "ok");
    refreshInstances();
    loadLibrary(true);
    renderModelPage(path);
  } catch(e){ toast(e.message, "err"); }
}

async function delPresetAt(path, name){
  if(!confirm(t("删除预设 {n}？", {n: name}))) return;
  try {
    await api("/api/models/params", {method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({path: path, name: name, params: null})});
    toast(t("已删除预设 {n}", {n: name}), "ok");
    renderModelPage(path);
  } catch(e){ toast(e.message, "err"); }
}

let cfgCache = null;
const rtState = { runtime_dirs: [] };
let modelDirs = [];

async function fetchConfig(){
  cfgCache = await api("/api/engine/config");
  return cfgCache;
}

// 只提交本次改动的字段，其余沿用服务端现值，避免把另一个面板的设置覆盖掉。
async function patchConfig(partial){
  const cur = cfgCache || await fetchConfig();
  const body = {
    listen: cur.listen,
    model_dirs: cur.model_dirs || [],
    runtime_dirs: cur.runtime_dirs || [],
    llama_server: cur.llama_server || "",
    max_instances: cur.max_instances,
    capacity_level: cur.capacity_level || "loose",
    load_timeout_sec: cur.load_timeout_sec,
    download_dir: cur.download_dir || ""
  };
  Object.assign(body, partial);
  // plugins=keep：这次保存只管这些字段，插件列表由插件接口自己维护，
  // 页面里那份旧快照不能覆盖掉刚装好或刚移除的结果。
  const j = await api("/api/engine/config?plugins=keep", {method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify(body)});
  cfgCache = null;
  return j;
}

/* ---------- 模型插件（容器 / 来源 / 应用） ---------- */
// 插件是带清单的压缩包：平台只做解压、登记、按 plugin.json 渲染参数，
// 至于这个社区叫什么、要哪些参数，是插件包自己的事。
//
// 三种角色分组显示：容器决定「有没有那一页」，来源是页面里的面板，
// 应用是独立功能。混在一个列表里，用户看不出自己装的是什么。
let pluginList = [];

// 分组顺序固定：先容器（页面本身），再来源（页面内容），最后应用。
const PLUGIN_GROUPS = [
  {kind: "repo-container", label: "仓库容器"},
  {kind: "repo-source", label: "模型来源"},
  {kind: "app", label: "独立应用"},
];

async function loadPlugins(){
  const box = $("#plugList");
  if(!box) return;
  try {
    const j = await api("/api/hub/plugins");
    pluginList = j.plugins || [];
    renderPlugins();
  } catch(e){ box.innerHTML = '<div class="empty">' + esc(e.message) + '</div>'; }
}

// pluginKind 补上缺省值：老包没有 kind，它们本来就是一个来源。
function pluginKind(p){ return (p && p.kind) || "repo-source"; }

function renderPlugins(){
  const box = $("#plugList");
  if(!box) return;
  if(!pluginList.length){
    box.innerHTML = '<div class="empty">' + t("还没有安装插件") + '</div>';
    return;
  }
  let html = "";
  // 来源在、容器不在：仓库页根本不会出现，这一点必须在这里说清楚，
  // 否则用户会以为插件没装上。
  const hasSource = pluginList.some(p => pluginKind(p) === "repo-source" && p.loaded);
  if(hasSource && !activeHubContainer()){
    html += '<div class="hint">' + t("来源已加载，但没有可用的仓库容器") + '</div>';
  }
  for(const g of PLUGIN_GROUPS){
    const rows = pluginList.filter(p => pluginKind(p) === g.kind);
    if(!rows.length) continue;
    html += '<div class="plug-group">' + t(g.label) + '</div>' + rows.map(pluginRow).join("");
  }
  box.innerHTML = html;
}

// pluginRow 是一张插件卡片：名字、状态、参数入口、停用/移除。
// 不再显示包内路径与超时——那是排错信息，不该摆在用户面前。
function pluginRow(p){
  const st = p.disabled ? {c:"", txt:t("已停用")} : (p.error ? {c:"bad", txt:t("加载失败")} : {c:"ok", txt:t("已加载")});
  const hasCfg = p.fields && p.fields.length;
  return `<div class="plug-row">
    <div style="min-width:0">
      <div class="plug-title">${esc(p.name || p.id)}${p.description ? `<span class="q" tabindex="0" data-tip="${escAttr(p.description)}"></span>` : ""}
        <span class="pill ${st.c}">${st.txt}</span>
        ${p.version ? `<span class="plug-tag">v${esc(p.version)}</span>` : ""}
      </div>
      ${p.error ? `<div class="plug-desc" style="color:var(--err)">${esc(p.error)}</div>` : ""}
    </div>
    <div class="plug-act">
      ${hasCfg ? `<button class="ghost sm" onclick="openPluginCfg(dec('${enc(p.id)}'))">${t("设置")}</button>` : ""}
      <button class="ghost sm" onclick="togglePlugin(dec('${enc(p.id)}'), ${p.disabled ? "false" : "true"})">${p.disabled ? t("启用") : t("停用")}</button>
      <button class="ghost sm danger" onclick="removePlugin(dec('${enc(p.id)}'))">${t("移除")}</button>
    </div>
  </div>`;
}

function pickPluginZip(){
  const el = $("#plugZip");
  if(!el) return;
  el.value = "";
  el.click();
}

// installPlugins 把一个或多个 .zip 交给后端：解压、登记、立即探测。
// 单个包失败不影响其它包，失败原因按文件名回显。
async function installPlugins(input){
  const files = Array.from(input.files || []);
  if(!files.length) return;
  const fd = new FormData();
  files.forEach(f => fd.append("file", f, f.name));
  try {
    const r = await fetch("/api/hub/plugins/install", {method:"POST", body:fd});
    const j = await r.json().catch(() => ({}));
    if(!r.ok) throw new Error(j.error || ("HTTP " + r.status));
    const bad = j.failed || [];
    if(bad.length) toast(bad.map(b => b.name + "：" + b.error).join("；"), "err");
    else toast(t("已安装 {n} 个插件", {n: (j.installed || []).length}), "ok");
    await loadPlugins();
    await loadHubSources();
  } catch(e){ toast(e.message, "err"); }
  finally { input.value = ""; }
}

async function togglePlugin(id, disabled){
  try {
    await api("/api/hub/plugins/" + encodeURIComponent(id) + "/toggle", {
      method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({disabled: !!disabled})
    });
    await loadPlugins();
    await loadHubSources();
  } catch(e){ toast(e.message, "err"); }
}

async function removePlugin(id){
  const p = pluginList.find(x => x.id === id) || {};
  askConfirm(t("移除插件"), t("将从列表移除并删除插件目录：") + (p.name || id), async () => {
    try {
      const j = await api("/api/hub/plugins/" + encodeURIComponent(id), {method:"DELETE"});
      if(j.notice) toast(j.notice, "err");
      await loadPlugins();
      await loadHubSources();
    } catch(e){ toast(e.message, "err"); }
  }, t("移除"));
}

// 插件参数面板：控件完全由插件包里的 plugin.json 决定。
// 平台不预设字段，所以加一个社区不需要改平台代码。
let cfgPluginId = "";
function openPluginCfg(id){
  const p = pluginList.find(x => x.id === id);
  if(!p || !p.fields || !p.fields.length) return;
  cfgPluginId = id;
  st("#plugPopTitle", p.name || p.id);
  $("#plugPopBody").innerHTML = p.fields.map((f, i) => {
    const cur = (p.config || {})[f.key] || "";
    // id 用下标而不是 key：key 是插件作者写的，带引号或空格就会把属性断开、选择器也失配。
    const fid = "cf_i" + i;
    let ctrl;
    if(f.type === "bool"){
      ctrl = `<label class="tog"><input type="checkbox" id="${fid}"${cur === "true" ? " checked" : ""}><span>${t("启用")}</span></label>`;
    } else if(f.type === "select"){
      ctrl = `<select id="${fid}">` + (f.options || []).map(o =>
        `<option value="${escAttr(o.value)}"${o.value === cur ? " selected" : ""}>${esc(o.label || o.value)}</option>`).join("") + `</select>`;
    } else {
      const type = f.type === "password" ? "password" : "text";
      ctrl = `<input id="${fid}" type="${type}" value="${escAttr(cur)}" placeholder="${escAttr(f.placeholder || "")}">`;
    }
    return `<div class="field"><label>${esc(f.label)}${f.required ? " *" : ""}${f.hint ? `<span class="q" tabindex="0" data-tip="${escAttr(t(f.hint))}"></span>` : ""}</label>${ctrl}</div>`;
  }).join("") + `<div style="display:flex;gap:8px;margin-top:12px">
      <button onclick="savePluginCfg()">${t("保存")}</button>
      <button class="ghost" onclick="closePluginCfg()">${t("取消")}</button>
    </div>`;
  $("#plugPop").hidden = false;
}

function closePluginCfg(){
  $("#plugPop").hidden = true;
  cfgPluginId = "";
}

async function savePluginCfg(){
  const p = pluginList.find(x => x.id === cfgPluginId);
  if(!p) return;
  const body = {};
  (p.fields || []).forEach((f, i) => {
    const el = $("#cf_i" + i);
    if(!el) return;
    body[f.key] = f.type === "bool" ? (el.checked ? "true" : "false") : el.value;
  });
  try {
    await api("/api/hub/plugins/" + encodeURIComponent(cfgPluginId) + "/config", {
      method:"POST", headers:{"Content-Type":"application/json"}, body: JSON.stringify({config: body})
    });
    closePluginCfg();
    await loadPlugins();
    await loadHubSources();
    toast(t("已保存"), "ok");
  } catch(e){ toast(e.message, "err"); }
}
/* ---------- 下载位置 ---------- */
// 下载落盘位置只在这里改；详情页与文件列表都读同一个值，不再各自写死第一个模型目录。
// 仓库页跑在 use-hub 进程，拿不到 use-engine 的 status；下载目录由后端跨插件
// models.paths 解析后经 /api/hub/download-target 返回。打开详情/文件弹窗时刷新。
let hubTarget = { dir: "" };
async function loadHubTarget(){
  if(PAGE !== "hub") return;
  try {
    const j = await api("/api/hub/download-target");
    hubTarget.dir = (j && j.dir) || "";
  } catch(e){ hubTarget.dir = ""; }
}
// 下载提示目录：引擎三页沿用本进程 status；仓库页用跨插件解析出的权威目录。
function downloadDirText(){
  if(PAGE === "hub") return hubTarget.dir || "";
  return (status.download_dir || (status.model_dirs || [])[0]) || "";
}

async function loadDownloadDir(){
  const el = $("#set_dl_dir");
  if(!el) return;
  try { const c = await fetchConfig(); el.value = c.download_dir || ""; }
  catch(e){
    // 读不到就别装成「没配置」：把状态写在框里，用户才知道是取值失败。
    el.value = "";
    el.placeholder = t("读取失败：") + e.message;
  }
}
async function saveDownloadDir(){
  const el = $("#set_dl_dir");
  const v = (el ? el.value : "").trim();
  try {
    await patchConfig({ download_dir: v });
    toast(t("已保存下载位置"), "ok");
    await refreshStatus();
  } catch(e){ toast(e.message, "err"); }
}
async function pickDownloadDir(){
  const el = $("#set_dl_dir");
  try {
    const r = await api("/api/dialog/folder", {method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({title: t("下载位置"), initial: el ? el.value.trim() : ""})});
    if(r && r.path && el) el.value = r.path;
  } catch(e){ toast(t("打开目录选择器失败：") + e.message, "err"); }
}

/* ---------- 运行时 ---------- */
async function loadRuntime(force){
  // 首次进来才放占位；之后重检不清空，否则内容先塌陷，滚动位置和已填的表单都会丢。
  if(!$("#rtBody").dataset.drawn) $("#rtBody").innerHTML = '<div class="empty">' + t("读取中…") + '</div>';
  let cfg;
  try { cfg = await fetchConfig(); }
  catch(e){ $("#rtBody").innerHTML = '<div class="empty">' + t("读取失败：") + esc(e.message) + '</div>'; return; }
  rtState.runtime_dirs = (cfg.runtime_dirs || []).slice();
  let rts = {runtimes:[], current:{}};
  // 列表拿不到时要说清是「失败了」而不是「一个都没有」，否则用户会去翻目录。
  let rtsErr = "";
  try { rts = await api("/api/runtimes" + (force ? "?refresh=1" : "")); } catch(e){ rtsErr = e.message || "error"; }
  try { await refreshInstances(); } catch(e){}   // 顶部状态卡要显示驻留实例数
  keepScroll(() => renderRuntime(cfg, rts, rtsErr));
  $("#rtBody").dataset.drawn = "1";
  if(force) toast(t("已重新检测运行时"), "ok");
}

// listen 在配置里是一整个 "host:port"，界面上拆成两个输入框，这里负责拆分与拼接。
function splitListen(v){
  const s = String(v || "").trim();
  const m = s.match(/^\[(.+)\]:(\d+)$/) || s.match(/^([^:]+):(\d+)$/);
  if (m) return [m[1], m[2]];
  return [s || "127.0.0.1", s ? "" : "8099"];
}
function joinListen(host, port){
  host = String(host || "").trim();
  const m = host.match(/^\[(.+)\]:(\d+)$/) || host.match(/^([^:]+):(\d+)$/);
  if (m) { host = m[1]; if (!String(port || "").trim()) port = m[2]; }
  const p = parseInt(port || "", 10);
  if (!host) return { err: "host", listen: "" };
  if (!(p > 0 && p < 65536)) return { err: "port", listen: "" };
  return { err: "", host, port: p, listen: (host.includes(":") ? "[" + host + "]" : host) + ":" + p };
}

function renderRuntime(cfg, rts, rtsErr){
  const cur = rts.current || {};
  const list = rts.runtimes || [];
  rtState.current = cur;
  // 当前使用的运行时可能排在后端打分很靠后的位置（老式目录名分数低），
  // 一滚动就看不见，用户会以为「切换没生效」。直接提到第一行。
  const ordered = list.slice().sort((a,b)=> (a.path===cur.path?-1:(b.path===cur.path?1:0)));
  const [cfgHost, cfgPort] = splitListen(cfg.listen);
  // 托管形态展示内核入口（用户浏览器里的地址），而非插件进程的内部回环端口。
  const lsHost = USE_MANAGED ? location.hostname : cfgHost;
  const lsPort = USE_MANAGED ? (location.port || (location.protocol === "https:" ? "443" : "80")) : cfgPort;
  rtState.origListen = cfg.listen;
  $("#rtBody").innerHTML = `
    <div style="display:grid;gap:20px">
      <div id="rtNow"></div>
      <div class="field">
        <label>${t("运行时搜索目录")}${q("只在这些目录里查找 llama-server")}</label>
        <div class="dir-list" id="rt_dir_list"></div>
        <div class="dir-add">
          <input id="rt_dir_input" data-i18n-ph="例如 <运行时目录>" placeholder="例如 <运行时目录>" onkeydown="if(event.key==='Enter'){event.preventDefault();addRuntimeDir()}">
          <button onclick="addRuntimeDir()">${t("添加目录")}</button>
        </div>
      </div>

      <div class="field">
        <label>${t("使用的运行时")}${q("点选即生效并写入配置，不用再点保存")}</label>
        <div class="scroll small" style="border:1px solid var(--line);border-radius:10px;max-height:392px">
          <table><tbody>${ordered.length ? ordered.map(r=>`<tr class="${r.path===cur.path?"cur-row":""}">
            <td style="width:34px"><input type="radio" name="rt" style="width:auto" ${cur.path===r.path?"checked":""}
                 ${r.ok?"":"disabled"} onchange="pickRuntime(dec('${enc(r.path)}'))"></td>
            <td><div>${esc(r.name)}${r.path===cur.path?` <span class="pill ok">${t("使用中")}</span>`:""}</div><div class="muted mono" style="font-size:11px">${esc(r.path)}</div></td>
            <td class="mono">${esc(r.backend)}</td><td class="mono">${esc(r.version||"—")}</td>
            <td style="width:150px">${r.ok?`<span class="pill ok">${t("可用")}</span>`
              :'<span class="pill bad" title="'+esc(r.err||"")+'">'+esc(explainErr(r.err))+'</span>'}</td>
          </tr>`).join("") : `<tr><td class="muted" style="padding:18px;text-align:center">${rtsErr
            ? esc(t("读取运行时列表失败：") + rtsErr)
            : t("还没有找到 llama-server，先在上面添加搜索目录")}</td></tr>`}</tbody></table>
        </div>
        <details class="pgroup adv" style="margin-top:10px"><summary>${t("高级：手动指定运行时路径")}${q("留空表示不指定；上面点选哪一份才用哪一份，改这里要点保存")}</summary>
          <input id="r_rt" data-i18n-ph="也可以直接指定运行时路径" placeholder="也可以直接指定运行时路径" value="${esc(cfg.llama_server||"")}">
        </details>
      </div>

      <div class="grid2">
        <div class="field"><label>${t("绑定地址")}${q("只让本机访问填 127.0.0.1，要让局域网访问填 0.0.0.0；改完需重启")}</label>
          <input id="r_host" value="${esc(lsHost)}" data-i18n-ph="127.0.0.1" placeholder="127.0.0.1" ${USE_MANAGED?"disabled":""}>
        </div>
        <div class="field"><label>${t("端口")}${q("接口与界面监听的端口，改完需重启")}</label>
          <input id="r_port" type="number" min="1" max="65535" value="${esc(lsPort)}" ${USE_MANAGED?"disabled":""}></div>
        ${USE_MANAGED ? `<div class="muted" style="grid-column:1/-1;font-size:12px;line-height:1.6">由 UnionStudio 平台统一监听并反向代理，绑定地址与端口由组装配置分配，此处只读；如需调整请改组装配置中的管理端口与插件端口。</div>` : ""}
        <div class="field"><label>${t("同时驻留的模型数上限")}${q("0 表示不限；超限时先卸掉空闲的模型")}</label>
          <input id="r_max" type="number" min="0" max="64" value="${cfg.max_instances}">
        </div>
        <div class="field"><label>${t("显存预留档位")}${q("越严格越不容易 OOM，代价是上下文或 GPU 层数更低")}<span class="muted" id="r_capv" style="margin-left:8px">—</span></label>
          <input id="r_cap" type="range" min="0" max="4" step="1" value="1" style="width:100%">
          <div style="display:flex;justify-content:space-between;font-size:11px;opacity:.55;margin-top:-2px">
            <span>0%</span><span>10%</span><span>35%</span><span>40%</span><span>50%</span>
          </div>
        </div>
        <div class="field"><label>${t("加载超时（秒）")}</label><input id="r_to" type="number" value="${cfg.load_timeout_sec}"></div>
      </div>
    </div>`;
  renderRuntimeDirs();
  renderRtNow();
  initCapSlider(cfg.capacity_level);
  applyI18n($("#rtBody"));
}

// 显存预留档位：滑块只有 5 格，和配置里的 capacity_level 一一对应，不允许任意百分比。
const CAP_LEVELS = [
  ["none", "无限制（0%）"],
  ["loose", "宽松（10%）"],
  ["normal", "正常（35%）"],
  ["cautious", "谨慎（40%）"],
  ["strict", "严格（50%）"]
];
function capIndex(level){
  const i = CAP_LEVELS.findIndex(x => x[0] === String(level || "").toLowerCase());
  return i < 0 ? 1 : i;
}
function capIdxOf(el){
  const n = parseInt(el && el.value || "1", 10);
  return Math.max(0, Math.min(CAP_LEVELS.length - 1, isNaN(n) ? 1 : n));
}
function initCapSlider(level){
  const el = $("#r_cap");
  if(!el) return;
  el.value = capIndex(level);
  const show = () => {
    const v = $("#r_capv");
    if(v) v.textContent = t(CAP_LEVELS[capIdxOf(el)][1]);
  };
  el.oninput = show;
  show();
}

// 运行时页顶部的「当前状态」：显示到底在用哪一份、现在有没有 llama-server
// 进程在跑，并给一个全部卸载的出口。这里必须说清「没有启动/关闭开关」的原因。
function renderRtNow(){
  const el = $("#rtNow");
  if(!el) return;
  const cur = rtState.current || {};
  const live = (instances || []).filter(i => i.state === "starting" || i.state === "ready");
  // 状态卡每 2 秒会被轮询刷一次，若无条件重建 DOM，按钮节点一直在被替换，
  // 鼠标还没按下去元素就没了。内容没变就不重绘（待确认态不算内容，见 setUnloadArmed）。
  const sig = [cur.path, cur.ok, live.length, live.map(i => i.model_path).join("|")].join("§");
  if(el.dataset.sig === sig) return;
  el.dataset.sig = sig;
  el.innerHTML = `<div class="rt-now">
    <div class="k">${t("当前使用")}</div>
    <div class="v">${esc(cur.name || (cur.path ? String(cur.path).split(/[\\/]/).slice(-2)[0] : t("还没选定")))}
      ${cur.path ? (cur.ok?`<span class="pill ok">${t("可用")}</span>`:`<span class="pill bad">${t("不可用")}</span>`) : ""}
    </div>
    <div class="mono muted" style="font-size:11px;word-break:break-all">${esc(cur.path || "—")}</div>
    <div class="row">
      <span>${live.length ? t("正在驻留 {n} 个模型", {n: live.length}) : t("当前没有 llama-server 进程在跑")}${q("加载模型时才会启动运行时，卸载后自动结束")}</span>
      ${live.length ? `<button id="rtUnloadAll" class="ghost sm" onclick="unloadAll()">${t("全部卸载")}</button>` : ""}
    </div>
  </div>`;
}

// 全部卸载：点一次就执行。卸载可逆（重新加载即可），不再叠一层确认弹窗，
// 免得用户点了没反应、或原生 confirm 把整个界面卡住。
async function unloadAll(){
  const live = (instances || []).filter(i => i.state === "starting" || i.state === "ready");
  if(!live.length) return;
  const btn = $("#rtUnloadAll");
  if(btn){ btn.disabled = true; btn.textContent = t("正在卸载…"); }
  try {
    const j = await api("/api/instances/batch", {method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({action:"stop", paths: live.map(i => i.model_path)}), timeout:180000});
    const bad = (j.results || []).filter(r => !r.ok);
    toast(bad.length ? t("有 {n} 个卸载失败：{e}", {n: bad.length, e: bad[0].error || ""}) : t("已全部卸载"), bad.length ? "err" : "ok");
  } catch(e){ toast(e.message, "err"); }
  refreshInstances();
  loadRuntime();
}

function renderRuntimeDirs(){
  const list = rtState.runtime_dirs || [];
  $("#rt_dir_list").innerHTML = list.length ? list.map((d,i)=>`<div class="dir-row">
      <span class="mono">${esc(d)}</span>
      <button class="ghost" onclick="rmRuntimeDir(${i})">${t("移除")}</button></div>`).join("")
    : `<div class="hint" style="padding:2px 0 4px">${t("还没有添加运行时搜索目录")}</div>`;
}
// 运行时目录改完就落盘并重检，跟模型目录一个套路：不必再点一次保存或重新检测。
async function persistRuntimeDirs(){
  try {
    await patchConfig({ runtime_dirs: rtState.runtime_dirs });
    await loadRuntime(true);
  } catch(e){ toast(e.message, "err"); }
}

function addRuntimeDir(){
  const inp = $("#rt_dir_input"); if(!inp) return;
  const raw = (inp.value||"").trim();
  if(!raw){
    // 输入框空着就弹系统的目录选择器，选完直接加进来
    pickFolder(t("选择运行时目录"), (rtState.runtime_dirs||[])[0] || "").then(dir => {
      if(!dir) return;
      if(!rtState.runtime_dirs.some(x => x.toLowerCase() === dir.toLowerCase())) rtState.runtime_dirs.push(dir);
      const cur = $("#rt_dir_input"); if(cur) cur.value = "";
      renderRuntimeDirs();
      persistRuntimeDirs();
      const again = $("#rt_dir_input"); if(again) again.focus();
    });
    return;
  }
  if(!rtState.runtime_dirs.some(x => x.toLowerCase() === raw.toLowerCase())) rtState.runtime_dirs.push(raw);
  inp.value = ""; renderRuntimeDirs(); persistRuntimeDirs();
}
function rmRuntimeDir(i){ rtState.runtime_dirs.splice(i,1); renderRuntimeDirs(); persistRuntimeDirs(); }

// 导出配置：文件里带产品名、版本、提交号、构建时间与配置结构版本，
// 换机器或升级后导入前，先看 _export 这几项就知道能不能直接用。
function exportCfg(){ location.href = (window.__USE_BASE__ || "") + "/api/engine/config/export"; }

// 设置页显示「当前版本 · 配置结构版本」，和导出文件里的 _export 对得上。

function pickImportCfg(){ const f = $("#cfgFile"); if(f) f.click(); }

// 导入分两步：先 dry 让用户看清楚要改什么，确认后再真正落盘。
async function importCfg(input){
  const f = input.files && input.files[0];
  if(!f) return;
  let text = "";
  try { text = await f.text(); } catch(e){ toast(t("读不了这个文件"), "err"); return; }
  input.value = "";                     // 允许连续选同一个文件
  try { JSON.parse(text); } catch(e){ toast(t("文件不是合法 JSON"), "err"); return; }
  let j;
  try {
    j = await api("/api/engine/config/import?dry=1", {method:"POST", headers:{"Content-Type":"application/json"}, body:text});
  } catch(e){ toast(e.message, "err"); return; }
  showImportPreview(f.name, text, j);
}

const CFG_FIELD_LABEL = {
  listen: "绑定地址 / 端口",
  llama_server: "运行时路径",
  model_dirs: "模型搜索目录",
  runtime_dirs: "运行时搜索目录",
  max_instances: "同时驻留的模型数上限",
  capacity_level: "显存预留档位",
  load_timeout_sec: "加载超时",
  modelscope_token: "旧版仓库令牌（已迁移到插件）"
};

function showImportPreview(name, text, j){
  const m = (j && j.meta) || {};
  const ch = (j && j.changes) || [];
  const warns = (j && j.warnings) || [];
  const src = m.from_product
    ? esc(m.from_product) + " " + esc(m.from_version || "?") + (m.from_built_at ? " · " + esc(fmtBuilt(m.from_built_at)) : "")
    : "—";
  const rows = ch.length
    ? ch.map(c => '<div class="hint"><span class="muted">' + esc(t(CFG_FIELD_LABEL[c.field] || c.field)) + '</span>' +
        '<div class="mono" style="margin-top:2px">' + esc(c.from || "—") + ' → ' + esc(c.to || "—") + '</div></div>').join("")
    : '<div class="muted">' + esc(t("没有变化，配置一致")) + '</div>';
  const warnHtml = warns.length
    ? '<div class="hint" style="color:#f0c274">' + warns.map(w => esc(w)).join("<br>") + '</div>' : "";
  modal(
    '<div class="modal">' +
      '<div class="modal-head"><h3>' + esc(t("导入配置")) + '</h3></div>' +
      '<div class="modal-body">' +
        '<div class="hint">' + esc(name) + ' → ' + src + '</div>' +
        '<div class="muted">' + esc(t("将覆盖以下设置")) + '</div>' +
        rows +
        warnHtml +
      '</div>' +
      '<div class="modal-foot">' +
        '<button class="ghost" onclick="closeModal()">' + esc(t("取消")) + '</button>' +
        '<button class="primary" onclick="applyImportCfg(this)">' + esc(t("应用")) + '</button>' +
      '</div>' +
    '</div>'
  );
  pendingImport = text;
}

let pendingImport = null;

async function applyImportCfg(btn){
  if(!pendingImport) return;
  if(btn){ btn.disabled = true; btn.textContent = t("正在应用…"); }
  try {
    const j = await api("/api/engine/config/import", {method:"POST", headers:{"Content-Type":"application/json"}, body:pendingImport});
    closeModal();
    pendingImport = null;
    toast(j.notice || t("导入成功"), j.notice ? "warn" : "ok");
    await loadRuntime();
    await loadLibrary(true);
    refreshAll();
  } catch(e){
    if(btn){ btn.disabled = false; btn.textContent = t("应用"); }
    toast(e.message, "err");
  }
}

async function saveRuntime(){
  const rtPath = $("#r_rt").value.trim();
  // 托管形态下绑定/端口只读且由平台分配：不校验界面上的内核入口地址，
  // 保存时把引擎自身 listen 原样回传，避免把展示用的内核 origin 写进 engine.json。
  let listenValue;
  if(USE_MANAGED){
    listenValue = rtState.origListen || "";
  } else {
    const jl = joinListen($("#r_host").value, $("#r_port").value);
    if(jl.err === "host"){ toast(t("请填写绑定地址，例如 127.0.0.1"), "err"); return; }
    if(jl.err === "port"){ toast(t("端口需在 1..65535 之间"), "err"); return; }
    listenValue = jl.listen;
  }
  // 手填的运行时路径会被后端记进搜索目录（授权来源），这里提前算出来提示用户
  let autoDir = "";
  if(rtPath){
    const d = rtPath.replace(/[\\/][^\\/]+$/, "");
    const norm = x => String(x||"").toLowerCase().replace(/[\\/]+$/,"");
    if(d && !(rtState.runtime_dirs||[]).some(x => norm(x) === norm(d))) autoDir = d;
  }
  const body = {
    runtime_dirs: rtState.runtime_dirs,
    llama_server: rtPath,
    listen: listenValue,
    max_instances: parseInt($("#r_max").value||"0",10),
    capacity_level: CAP_LEVELS[capIdxOf($("#r_cap"))][0],
    load_timeout_sec: parseInt($("#r_to").value||"240",10)
  };
  try {
    const j = await patchConfig(body);
    toast(j.notice || (autoDir ? t("已保存，并把 {d} 加入运行时搜索目录", {d: autoDir}) : t("运行时配置已保存")), "ok");
    await loadRuntime();
    refreshAll();
  } catch(e){ toast(explainErr(e.message), "err"); }
}

async function pickRuntime(path){
  try {
    await api("/api/runtimes/select", {method:"POST", headers:{"Content-Type":"application/json"}, body:JSON.stringify({path})});
    const parts = String(path).split(/[\\/]/);
    toast(t("已切换并保存运行时：{n}", {n: (parts[parts.length-2] || path)}), "ok");
    if($("#r_rt")) $("#r_rt").value = path;
    loadRuntime();          // 重绘：把「使用中」徽标与置顶行换到新选中的那份
    refreshStatus();
  } catch(e){
    toast(explainErr(e.message), "err");
    loadRuntime();   // 失败时把单选状态退回后端真实的当前运行时
  }
}

/* ---------- 模型搜索目录 ---------- */
async function loadModelDirs(){
  $("#mdBody").innerHTML = '<div class="empty">' + t("读取中…") + '</div>';
  try { const cfg = await fetchConfig(); modelDirs = (cfg.model_dirs || []).slice(); }
  catch(e){ $("#mdBody").innerHTML = '<div class="empty">' + t("读取失败：") + esc(e.message) + '</div>'; return; }
  renderModelDirs();
}
let mdBusy = false;
function renderModelDirs(){
  const dis = mdBusy ? " disabled" : "";
  $("#mdBody").innerHTML = `
    <div class="dir-list" id="md_list"></div>
    <div class="dir-add">
      <input id="md_input" data-i18n-ph="例如 <模型目录>" placeholder="例如 <模型目录>" onkeydown="if(event.key==='Enter'){event.preventDefault();addModelDir()}"${dis}>
      <button onclick="addModelDir()"${dis}>${t("添加目录")}</button>
    </div>
    ${mdBusy ? `<div class="hint">${t("正在保存并探测…")}</div>` : ""}`;
  $("#md_list").innerHTML = modelDirs.length ? modelDirs.map((d,i)=>`<div class="dir-row">
      <span class="mono">${esc(d)}</span>
      <button class="ghost" onclick="rmModelDir(${i})"${dis}>${t("移除")}</button></div>`).join("")
    : `<div class="hint" style="padding:2px 0 4px">${t("还没有添加目录，模型库为空")}</div>`;
  applyI18n($("#mdBody"));
}
// 让本机后端弹出系统目录选择器。浏览器拿不到绝对路径，只能这样取。
let pickingFolder = false;
async function pickFolder(title, initial){
  if(pickingFolder){ toast(t("已经有一个选择窗口在等操作"), "err"); return ""; }
  pickingFolder = true;
  try {
    const r = await api("/api/dialog/folder", {
      method: "POST", headers: {"Content-Type": "application/json"},
      body: JSON.stringify({title: title || "", initial: initial || ""}), timeout: 300000
    });
    return (r && r.path) || "";
  } catch(e){
    toast(e.message || t("打开目录选择器失败"), "err");
    return "";
  } finally {
    pickingFolder = false;
  }
}

// 目录一改就落盘并立刻探测：不存在“加了目录但要再点一次保存才生效”的中间态。
async function persistModelDirs(){
  if(mdBusy) return;
  mdBusy = true;
  const keep = modelDirs.slice();
  renderModelDirs();
  try {
    await patchConfig({model_dirs: keep});
    await loadModelDirs();     // 回读服务端真实值，失败时界面自动退回
    await refreshModels();     // 立即探测
    toast(t("目录已更新，正在探测模型"), "ok");
  } catch(e){
    toast(e.message, "err");
    await loadModelDirs();
  } finally {
    mdBusy = false;
    renderModelDirs();
  }
}
function addModelDir(){
  if(mdBusy) return;
  const inp = $("#md_input"); if(!inp) return;
  const raw = (inp.value||"").trim();
  if(!raw){
    pickFolder(t("选择模型目录"), modelDirs[0] || "").then(dir => {
      if(!dir) return;
      if(!modelDirs.some(x => x.toLowerCase() === dir.toLowerCase())) modelDirs.push(dir);
      persistModelDirs();
    });
    return;
  }
  if(!modelDirs.some(x => x.toLowerCase() === raw.toLowerCase())) modelDirs.push(raw);
  inp.value = "";
  persistModelDirs();
}
function rmModelDir(i){
  if(mdBusy) return;
  modelDirs.splice(i,1);
  persistModelDirs();
}

/* ---------- 模型社区来源 ---------- */

// hubSources 是全部社区来源插件，hubContainers 是声明页面容器的插件。
// 导航「模型仓库」由容器决定：没有加载成功的容器，就没有这一页。
// hubPanels 按插件保存各自的检索状态：切走再切回来，还是原来那一页。
let hubSources = [], hubContainers = [], hubSourceId = "";
// hubNavReady 表示 /api/hub/sources 至少成功拉过一次；hubSig 是容器与来源的状态指纹，
// 轮询只在指纹变化时重绘。
let hubNavReady = false, hubSig = "";
// 当前面板的状态：检索词、结果、分页、选中仓库、详情，以及检索中标志。
// 这些都是切面板时要保存 / 恢复的对象，必须显式声明——漏一个，hubSnapshot 一读就抛
// ReferenceError，切换和记忆会一起失效。
let hubTotal = 0, hubQ = "", hubPage = 1, hubSel = "", hubDetail = null, hubBusy = false, hubListErr = "";
const hubPanels = new Map();
// hubPageLoaded 表示容器自带的页面已经挂上了；hubViews 是各来源自带的视图（view.js）。
// 页面属于容器、结果区属于来源，平台这两样都只负责挂载和转发。
let hubPageLoaded = false;
const hubViews = {};

// ensureHubPage 取容器自带的页面并挂到 #hubMount。
// 容器没带页面、或这一页根本没容器时返回 false，页面只剩平台那句空态说明。
async function ensureHubPage(){
  if(hubPageLoaded) return true;
  const box = $("#hubMount");
  if(!box) return false;
  try {
    const j = await api("/api/hub/page");
    box.innerHTML = j && j.page ? j.page : "";
    hubPageLoaded = !!box.querySelector("#hubBody");
  } catch(e){
    box.innerHTML = "";
    hubPageLoaded = false;
  }
  // 页面是插件写的，文案里带的 data-i18n 要跟当前语言再对一次。
  applyI18n();
  return hubPageLoaded;
}

// loadHubViews 取来源自带的结果视图。视图脚本只定义一个 renderItem(m)，
// 拿到的就是这个仓库对象；要更多数据一律走平台接口，不直连别家。
async function loadHubViews(){
  const list = hubVisibleSources().filter(s => s.view && hubViews[s.id] === undefined);
  for(const s of list){
    try {
      const r = await fetch("/api/hub/view/" + encodeURIComponent(s.id) + "/view.js", {cache: "no-store"});
      if(!r.ok){ hubViews[s.id] = null; continue; }
      const code = await r.text();
      // 视图跑在页面里，所以只给它一个返回值：函数自己不能碰 DOM 之外的任何东西。
      const fn = new Function(code + "\n;return typeof renderItem === 'function' ? renderItem : null;")();
      hubViews[s.id] = typeof fn === "function" ? {item: fn} : null;
    } catch(e){ hubViews[s.id] = null; }
  }
}

// hubSrcParam 返回拼接在接口地址后面的来源参数；没选来源时不带。
function hubSrcParam(sep){
  return hubSourceId ? (sep || "&") + "source=" + encodeURIComponent(hubSourceId) : "";
}

// activeHubSource 是当前面板背后的来源描述（含它声明的能力清单）。
function activeHubSource(){
  return (hubSources || []).find(s => s.id === hubSourceId) || null;
}

// hubCan 判断当前来源是否声明了某个能力。界面上的入口一律走这里，
// 不按社区名字写死：插件声明了才有，没声明就不出现。
function hubCan(op){
  const s = activeHubSource();
  return !!(s && (s.capable || []).includes(op));
}

// loadHubSources 取一次容器与来源，画导航、标签条和页面主体。
// 加载失败的插件也留一个标签，点开能看到失败原因，而不是整块消失。
async function loadHubSources(){
  try {
    const j = await api("/api/hub/sources");
    applyHubSources(j);
  } catch(e){
    // 接口挂了不能装没事：页面会停在「有搜索框」的假可用态，点了没反应。
    const msg = (e && e.message) || "";
    if(!hubNavReady){
      const el = $("#hubErrMsg");
      if(el) el.textContent = t("加载来源失败") + (msg ? "：" + msg : "");
      showHubBlock("err");
      if($("#hubTabs")) $("#hubTabs").style.display = "none";
      if($("#hubSearchBtn")) $("#hubSearchBtn").disabled = true;
      if($("#hubQuery")) $("#hubQuery").disabled = true;
    }
    if($("#hubPill")) st("#hubPill", t("加载失败"));
  }
}

// applyHubSources 把一次接口结果落到状态上，再统一重绘。
// 轮询也走这里，所以「装/删容器之后页面变样」只有一条代码路径。
function applyHubSources(j){
  hubContainers = j.containers || [];
  hubSources = j.sources || [];
  hubSig = hubSigOf(j);
  hubNavReady = true;
  const cur = activeHubContainer();
  if(cur){
    const list = hubVisibleSources();
    if(!list.some(s => s.id === hubSourceId)){
      hubSourceId = list.some(s => s.id === j["default"]) ? j["default"] : ((list[0] && list[0].id) || "");
    }
  } else {
    hubSourceId = "";
  }
  applyHubNav();
  renderHubView();
  // 页面可能刚被装上（在别的窗口装了容器）：挂上再画一次，不然只能看到空态。
  // 没有容器时不去要页面：那一页本来就不该有正文，少一次没意义的 404。
  if(!hubPageLoaded && activeHubContainer()) ensureHubPage().then(renderHubView);
  // 来源自带视图的，把结果区交给它：视图没到之前先按容器缺省样式画。
  loadHubViews().then(() => { if($("#hubWrap")) renderHubList(); });
  // 来源清单变了，插槽声明也可能变了（装上、停用、删除）：立刻对齐一次。
  refreshSlots();
}

// hubSigOf 是「容器与来源此刻长什么样」的指纹：轮询只在它变了的时候重绘，
// 否则每 6 秒把正在看的内容重排一遍，输入框和滚动位置都会跳。
function hubSigOf(j){
  const cs = (j.containers || []).map(c => [c.id, c.loaded ? 1 : 0, c.name || "", c.layout || "", c.error || ""].join(":"));
  const ss = (j.sources || []).map(s => [s.id, s.loaded ? 1 : 0, s.container || "", s.name || "", s.error || ""].join(":"));
  return cs.join("|") + "#" + ss.join("|");
}

// activeHubContainer 本期只渲染一个容器：优先 layout=hub 的那个。
// 多容器要等页面能按 hub:<id> 区分之后再说，现在声明了两个容器也只会有第一个生效。
function activeHubContainer(){
  const list = (hubContainers || []).filter(c => c && c.loaded);
  return list.find(c => (c.layout || "hub") === "hub") || list[0] || null;
}

// hubContainerLabel 是导航与页标题上的文案：容器叫什么就叫什么。
// 随包发布的容器名字就是「模型仓库」，跟着界面语言走；第三方容器用自己的名字，不翻译。
function hubContainerLabel(c){
  if(!c) return t("模型仓库");
  return (c.name && c.name !== "模型仓库") ? c.name : t("模型仓库");
}

// hubVisibleSources 只留挂在这个容器下、真正是来源的插件。
// 容器缺失时返回空：来源装着也不渲染，但设置页照常能改它。
function hubVisibleSources(){
  const c = activeHubContainer();
  if(!c) return [];
  return hubSources.filter(s => (s.kind || "repo-source") === "repo-source" && (s.container || "hub") === c.id);
}

// showHubBlock 在「有内容 / 没容器 / 没来源 / 加载失败」之间切换，一次只显示一个。
// 这四个块的 CSS 都自带 display，靠 hidden 属性切换，必须配合 CSS 里的 [hidden] 规则。
function showHubBlock(which){
  const map = [["#hubBody", "body"], ["#hubNone", "none"], ["#hubEmpty", "empty"], ["#hubErr", "err"]];
  map.forEach(([sel, name]) => { const el = $(sel); if(el) el.hidden = name !== which; });
  // 挂载点是容器的地盘：没有加载成功的容器时整块藏起来，别留一段空白。
  const mount = $("#hubMount");
  if(mount) mount.hidden = which === "none";
}

// renderHubView 决定这一页现在该长什么样：
// 有容器有来源 → 检索界面；有容器没来源 → 一句空态；没容器 → 「去设置装容器」。
function renderHubView(){
  const cur = activeHubContainer();
  const list = hubVisibleSources();
  const hasBody = !!cur && list.length > 0;
  showHubBlock(hasBody ? "body" : (cur ? "empty" : "none"));
  renderHubTabs();
  const btn = $("#hubSearchBtn"), inp = $("#hubQuery");
  if(btn) btn.disabled = !hasBody;
  if(inp) inp.disabled = !hasBody;
  if(hasBody){
    restoreHubPanel(hubSourceId);
  } else {
    hubPanels.clear();
    if($("#hubPill")) st("#hubPill", t("未检索"));
  }
}

// pollHubSources 让界面自己跟上外部变化：在别的窗口装/删插件，或者直接删掉
// plugins/<id>/，这里几秒内就能反映出来，不用刷新页面。
async function pollHubSources(){
  try {
    const j = await api("/api/hub/sources");
    if(hubSigOf(j) !== hubSig){
      // 结构变了要重绘，但这一屏是用户正在看的：先把检索词、结果和选中项存成快照，
      // 重绘后按快照放回去；来源自己出错或掉了就不还原，让失败态照常露出来。
      const next = (j.sources || []).find(s => s.id === hubSourceId);
      if(hubSourceId && $("#hubQuery") && next && next.loaded && !next.error) hubPanels.set(hubSourceId, hubSnapshot());
      applyHubSources(j);
    }
  } catch(e){}
}

function renderHubTabs(){
  const box = $("#hubTabs");
  if(!box) return;
  const list = hubVisibleSources();
  box.style.display = list.length ? "" : "none";
  box.innerHTML = list.map(s => {
    const bad = s.error ? " bad" : "";
    const act = s.id === hubSourceId ? " active" : "";
    const title = s.error || (s.name || s.id);
    return `<button class="hub-tab${act}${bad}" title="${escAttr(title)}" onclick="switchHub(dec('${enc(s.id)}'))"><span class="dot"></span>${esc(s.name || s.id)}</button>`;
  }).join("");
}

// applyHubNav 让左侧导航跟着容器走：没有加载成功的容器就没有「模型仓库」这一项。
function applyHubNav(){
  // 导航项与页头由内核壳画：这一项一直在，容器缺失由页面自己的空态说明。
}

// hubSnapshot / hubRestore 是每个面板的「记忆」：检索词、结果、选中仓库、滚动内容都在里面。
function hubSnapshot(){
  return {
    models: hubModels, total: hubTotal, q: hubQ, page: hubPage, sel: hubSel, detail: hubDetail,
    wrap: $("#hubWrap").innerHTML, detailHTML: $("#hubDetail").innerHTML,
    foot: $("#hubFoot").innerHTML, footShow: $("#hubFoot").style.display !== "none",
    query: $("#hubQuery").value, gguf: $("#hubGGUF").checked, pill: $("#hubPill").textContent
  };
}

function hubRestore(st){
  hubModels = st.models || []; hubTotal = st.total || 0; hubQ = st.q || "";
  hubPage = st.page || 1; hubSel = st.sel || ""; hubDetail = st.detail || null;
  // 页面由容器提供，可能还没挂上：取不到节点就先只落状态，挂上后会重画。
  if($("#hubWrap")) $("#hubWrap").innerHTML = st.wrap;
  if($("#hubDetail")) $("#hubDetail").innerHTML = st.detailHTML;
  if($("#hubFoot")){
    $("#hubFoot").innerHTML = st.foot || "";
    $("#hubFoot").style.display = st.footShow ? "" : "none";
  }
  if($("#hubQuery")) $("#hubQuery").value = st.query || "";
  if($("#hubGGUF")) $("#hubGGUF").checked = !!st.gguf;
  st("#hubPill", st.pill || t("未检索"));
}

function resetHubPanel(){
  hubModels = []; hubTotal = 0; hubQ = ""; hubPage = 1; hubSel = ""; hubDetail = null;
  const src = hubSources.find(s => s.id === hubSourceId);
  // 加载失败的来源：原因常驻列表区，不用再等用户点一次检索才看见。
  hubListErr = (src && src.error) ? src.error : "";
  const wrap = $("#hubWrap"), detail = $("#hubDetail"), foot = $("#hubFoot");
  if(!wrap) return; // 页面还没挂上：等 ensureHubPage 回来会重画。
  if(src && src.error){
    wrap.innerHTML = '<div class="empty">' + esc(src.error) + '</div>';
    if(detail) detail.innerHTML = '<div class="empty">' + t("从左侧选择一个模型查看详情") + '</div>';
    st("#hubPill", t("加载失败"));
  } else {
    wrap.innerHTML = '<div class="empty">' + t("输入关键词检索模型") + '</div>';
    if(detail) detail.innerHTML = '<div class="empty">' + t("从左侧选择一个模型查看详情") + '</div>';
    st("#hubPill", t("未检索"));
  }
  if(foot){ foot.innerHTML = ""; foot.style.display = "none"; }
  if($("#hubQuery")) $("#hubQuery").value = "";
}

function restoreHubPanel(id){
  const st = hubPanels.get(id);
  if(st){ hubRestore(st); return; }
  // 没有快照：至少把已经敲进去、还没检索的词留住，别让一次心跳清掉用户正在输入的内容。
  const keep = ($("#hubQuery") && $("#hubQuery").value || "").trim();
  resetHubPanel();
  if(keep && $("#hubQuery")) $("#hubQuery").value = keep;
}

// switchHub 切面板：先把当前面板存起来，再恢复目标面板。
function switchHub(id){
  if(!id || id === hubSourceId) return;
  if(hubSourceId) hubPanels.set(hubSourceId, hubSnapshot());
  hubSourceId = id;
  renderHubTabs();
  restoreHubPanel(id);
}

function hubOnlyGguf(){
  const el = $("#hubGGUF");
  return !!(el && el.checked);
}

// 检索魔搭：分页参数走后端 snake_case 的 page/page_size，size 上限 50。
// append=true 时接着加载下一页，用于「加载更多」。
async function hubSearch(append){
  const inp = $("#hubQuery");
  if(!inp) return; // 页面还没挂上
  const q = inp.value.trim();
  if(!q){ toast(t("请输入关键词"),"err"); return; }
  if(hubBusy) return;
  const wrapped = $("#hubWrap");
  if(!append){
    hubQ = q; hubPage = 1; hubModels = []; hubTotal = 0; hubListErr = "";
    wrapped.innerHTML = '<div class="empty">' + t("检索中…") + '</div>';
  } else {
    hubPage++;
  }
  hubBusy = true;
  try {
    // 勾了「仅 GGUF」就把关键字加上 gguf，让服务端直接过滤（30000+ 条里绝大部分是 safetensors 权重）
    const kw = hubOnlyGguf() ? (q + " gguf") : q;
    const j = await api(`/api/hub/search?q=${encodeURIComponent(kw)}&page=${hubPage}&size=40${hubSrcParam()}`);
    const list = j.models || [];
    hubTotal = j.total || (append ? hubModels.length + list.length : list.length);
    hubModels = append ? hubModels.concat(list) : list;
    st("#hubPill", (hubOnlyGguf() ? t("仅 GGUF · ") : t("命中 ")) + fmtNum(hubTotal));
    if(!hubModels.length){
      wrapped.innerHTML = '<div class="empty">' + t("没有找到模型，换个关键词试试") + '</div>';
      $("#hubDetail").innerHTML = '<div class="empty">' + t("从左侧选择一个模型查看详情") + '</div>';
      return;
    }
    renderHubList();
    if(!append){
      // 默认打开第一个 GGUF 仓库，省得点进去发现是 safetensors 原始权重
      const first = hubModels.find(m => /gguf/i.test(m.id) || (m.tags||[]).some(t=>/gguf/i.test(String(t)))) || hubModels[0];
      openHubDetail(dec(enc(first.id)));
    } else {
      // 加载更多之后把新内容滚进视野
      wrapped.scrollTop = wrapped.scrollHeight;
    }
  } catch(e){
    if(append) hubPage--;
    // 离线时给出「先放着」的说法，别把 DNS/拨号错误原样甩到界面上。
    const msg = e && e.code === "offline"
      ? t("离线：连不上模型社区，检索和下载稍后再试。本地模型、加载与运行不受影响。")
      : e.message;
    // 失败原因要留在列表区：toast 五秒就没了，之后页面看起来就像「点了没反应」。
    hubListErr = msg;
    renderHubList();
    toast(msg, "err");
  } finally {
    hubBusy = false;
  }
}

function hubShort(id){ const p = String(id||"").split("/"); return p[p.length-1] || id; }

// 同一模型的原始权重、GGUF、FP8 往往分成几个仓库，按 family 收成一条，
// 点进去再选版本——和模型商店里的「一个模型 + 多个下载选项」一致。
// 检索结果里能不能下 GGUF：名字带 gguf 的是一类，更多仓库是在 tags 里声明 library:gguf。
function repoGGUF(m){
  if(!m) return false;
  if(/gguf/i.test(m.id || "")) return true;
  return (m.tags || []).some(x => /gguf/i.test(String(x)));
}

function hubGroups(){
  const map = new Map();
  for(const m of hubModels){
    const k = m.family || m.id;
    if(!map.has(k)) map.set(k, []);
    map.get(k).push(m);
  }
  return [...map.entries()].map(([k, list]) => {
    const gguf = list.filter(repoGGUF);
    const pool = gguf.length ? gguf : list;
    const rep = pool.slice().sort((a,b)=>(b.downloads||0)-(a.downloads||0))[0];
    return {key: k, list, rep, gguf: gguf.length > 0, sel: list.some(x => x.id === hubSel)};
  });
}

// 列表上显示的模型名：去掉发布格式后缀，只留模型自己的名字。
function famLabel(rep){
  return hubShort(rep.id).replace(/[-_](gguf|ggml|awq|gptq|fp8|fp16|bf16|int4|int8|mlx)$/i, "");
}

function renderHubList(){
  const wrap = $("#hubWrap");
  const foot = $("#hubFoot");
  if(!wrap) return; // 页面还没挂上（容器页面是异步取的）
  keepScroll(() => {
  if(!hubModels.length){
    // 失败原因优先：没有结果可能是「真的没有」，也可能是根本没请求成功。
    wrap.innerHTML = '<div class="empty">' + esc(hubListErr || t("输入关键词检索模型")) + '</div>';
    if(foot) foot.style.display = "none";
    return;
  }
  wrap.innerHTML = hubGroups().map(g => {
    const rep = g.rep;
    const desc = rep.description || (rep.tasks||[]).join(" · ") || "";
    const dl = Math.max(...g.list.map(x=>x.downloads||0));
    const likes = Math.max(...g.list.map(x=>x.likes||0));
    const when = g.list.map(x=>x.last_modified).filter(Boolean).sort().pop();
    // 来源带视图时，这一列交给它的 renderItem 画；没有视图就用容器的缺省排版。
    const view = hubViews[hubSourceId];
    const main = (view && typeof view.item === "function") ? view.item(rep, g) : `
      <div class="hub-item-main">
        <div class="hub-item-title"><span class="name">${esc(famLabel(rep))}</span>
          ${g.list.length>1?`<span class="hub-ver">${t("{n} 个版本", {n: g.list.length})}</span>`:""}
          ${g.gguf?`<span class="hub-ver ok">GGUF</span>`:`<span class="hub-ver">${t("仅原始权重")}</span>`}
        </div>
        <div class="hub-item-desc">${esc(desc)}</div>
        <div class="hub-item-meta">
          <span>↓ ${fmtNum(dl)}</span><span>☆ ${fmtNum(likes)}</span>
          ${relTime(when) !== "—" ? `<span>${relTime(when)}</span>` : ""}
        </div>
        ${capTags(rep.tags).filter(c=>c.label!=="GGUF").length ? `<div class="hub-caps">${capTags(rep.tags).filter(c=>c.label!=="GGUF").map(c=>`<span>${c.icon} ${c.label}</span>`).join("")}</div>` : ""}
      </div>`;
    return `
    <div class="hub-item ${g.sel?"active":""}" data-id="${esc(rep.id)}" onclick="openHubDetail(dec('${enc(rep.id)}'))">
      <div class="hub-avatar" data-owner="${escAttr((rep.id||"").split("/")[0] || "?")}" data-letter="${escAttr((rep.id||"?").slice(0,1).toUpperCase())}">${esc((rep.id||"?").slice(0,1).toUpperCase())}</div>
      ${main}
    </div>`;
  }).join("");
  if(foot){
    foot.style.display = "flex";
    const shown = hubGroups().length;
    foot.innerHTML = hubModels.length < hubTotal
      ? `<span class="grow">${t("已显示 {a} 个模型 · 共 {b} 个仓库", {a: fmtNum(shown), b: fmtNum(hubTotal)})}</span>
         <button onclick="hubSearch(true)">${t("加载更多")}</button>`
      : `<span class="grow">${t("共 {a} 个模型 · {b} 个仓库", {a: fmtNum(shown), b: fmtNum(hubTotal)})}</span>`;
  }
  });
  hydrateHubLogos();
}

// 发布方商标：检索结果只自带「组织/仓库」这样的 id，头像得按组织去问一次。
// 同一个组织只问一次，问不到就保留首字母。
// 拿到的地址也未必打得开（个别组织登记的资源域名就是坏的），加载失败退回首字母。
function logoFail(img){
  const p = img.parentNode;
  if(p && p.dataset && p.dataset.letter) p.textContent = p.dataset.letter;
  else img.remove();
}
const hubLogo = {};
async function hydrateHubLogos(){
  const queue = [...document.querySelectorAll("#hubWrap .hub-avatar[data-owner]")].filter(el => !el.dataset.hl);
  if(!queue.length) return;
  const one = async (el) => {
    el.dataset.hl = "1";
    const ow = el.dataset.owner;
    if(!ow || ow === "?") return;
    let url = hubLogo[ow];
    if(url === undefined){
      try {
        const r = await api("/api/hub/logo?owner=" + encodeURIComponent(ow) + hubSrcParam(), {timeout:25000});
        url = (r && r.logo) || "";
        hubLogo[ow] = url;
      } catch(e){ url = ""; }
    }
    if(url && el.isConnected){
      el.innerHTML = `<img src="${escAttr(url)}" alt="" loading="lazy" onerror="logoFail(this)">`;
    }
  };
  const worker = async () => { while(queue.length) await one(queue.shift()); };
  await Promise.all([worker(), worker(), worker()]);
}

function capTags(tags){
  const tg = (tags||[]).map(x=>String(x).toLowerCase()).join(" ");
  const out = [];
  if(/vision|image-text|multimodal|image_to_text|视觉/.test(tg)) out.push({icon:"◉", label:t("视觉")});
  if(/tool|function-calling|agent/.test(tg)) out.push({icon:"⚒", label:t("工具调用")});
  if(/reasoning|thinking|chain-of-thought/.test(tg)) out.push({icon:"◍", label:t("推理")});
  if((tags||[]).some(x => /gguf/i.test(String(x)))) out.push({icon:"▣", label:"GGUF"});
  return out;
}

async function openHubDetail(repo){
  hubSel = repo;
  // 只切换高亮，不整表重绘，避免长列表被拉回顶部
  document.querySelectorAll("#hubWrap .hub-item").forEach(el => {
    el.classList.toggle("active", el.dataset.id === repo);
  });
  const box = $("#hubDetail");
  box.innerHTML = '<div class="empty">' + t("读取中…") + '</div>';
  try {
    const [, d] = await Promise.all([
      loadHubTarget(),
      api("/api/hub/detail?repo=" + encodeURIComponent(repo) + hubSrcParam(), {timeout:45000})
    ]);
    hubDetail = d;
    box.innerHTML = detailHTML(d);
    box.scrollTop = 0;
  } catch(e){
    box.innerHTML = '<div class="empty">' + esc(e.message) + '</div>';
  }
}

// 这个仓库能不能直接加载：登记了量化档位，或者魔搭自己标了 GGUF。
function isGGUF(d){ return !!d && ((d.format||"").toUpperCase().includes("GGUF") || (d.quants||[]).length > 0); }

function kv(label, val){ return `<span class="kv"><i>${esc(label)}</i>${esc(val)}</span>`; }

function detailHTML(d){
  const m = hubModels.find(x => x.id === d.repo) || {};
  const params = fmtParams(m.params);
  const desc = d.description || m.description || (m.tasks||[]).join(" · ") || "";
  const quants = d.quants || [];
  const dir = downloadDirText();
  const fileCount = quants.reduce((a,q)=>a + ((q.files||[]).length||1), 0);
  // 版本列表跟详情一起回来了，打开就能换，不用再发一次请求。
  const sibs = (d.siblings || [])
    .filter(x => x.repo && x.repo.toLowerCase() !== (d.repo || "").toLowerCase());
  const ggufSibs = sibs.filter(x => x.gguf);
  // 列表已经把同一模型的仓库收成一行，其余发布者的版本在详情里换：
  // GGUF 页列其他 GGUF 版本；原始权重页的下载区已经给了 GGUF 直达按钮，这里只兜底列同族仓库。
  const sibRest = isGGUF(d) ? sibs.filter(x => x.gguf) : (ggufSibs.length ? [] : sibs);
  const sibRow = sibRest.length ? `<div class="hd-section">${t("这个模型的其他版本")}</div>
    <div class="sib-row">${sibRest.slice(0,6).map(s=>`<button class="ghost sm" onclick="openHubDetail(dec('${enc(s.repo)}'))">
      ${s.gguf?`<b>GGUF</b> `:""}${esc(s.repo)}</button>`).join("")}</div>` : "";
  // 默认选最常用的 Q4_K_M，没有就选第一个
  let defIdx = quants.findIndex(q => /^Q4_K_M$/i.test(q.name));
  if(defIdx < 0) defIdx = 0;
  const defQ = quants[defIdx];
  // 「全部下载」只在来源自己声明了 bulk 时出现：入口按能力协商给，不按社区写死。
  const bulkRow = hubCan("bulk")
    ? `<div class="dl-row" style="justify-content:flex-end;margin-top:8px"><button onclick="downloadAll()">${t("全部下载")}</button></div>`
    : "";
  return `
    <div class="hd-title"><span class="repo">${esc(d.repo)}</span>
      <button class="ghost" style="padding:2px 8px" title="${t("复制仓库名")}" onclick="copyRepo(dec('${enc(d.repo)}'))">⧉</button></div>
    <div class="hd-stats">
      <span>↓ <b class="mono">${fmtNum(d.downloads)}</b></span>
      <span>☆ <b class="mono">${fmtNum(d.stars)}</b></span>
      <span>${d.updated_at ? t("{rel}更新", {rel: relTime(d.updated_at)}) : t("更新时间未知")}</span>
      ${d.org_full_name||d.org_name ? `<span>${esc(d.org_full_name||d.org_name)}</span>` : ""}
      ${d.homepage ? `<span style="margin-left:auto"><a href="${escAttr(d.homepage)}" target="_blank" rel="noopener">${t("在魔搭打开 ↗")}</a></span>` : ""}
    </div>
    <p class="hd-desc">${esc(desc || t("该仓库没有填写简介"))}</p>
    <div class="hd-badges">
      ${params ? kv("params", params) : ""}
      ${d.arch ? kv("arch", d.arch) : ""}
      ${d.format ? kv("format", d.format) : ""}
      ${d.license ? kv("license", d.license) : ""}
      ${d.storage_size ? kv("files", fmtBytes(d.storage_size)) : ""}
      ${(d.tasks||[]).map(x=>`<span class="cap">${esc(x)}</span>`).join("")}
      ${capTags(d.tags).filter(c=>c.label!=="GGUF").map(c=>`<span class="cap">${c.icon} ${c.label}</span>`).join("")}
    </div>
    <div class="hd-section">${t("下载")}</div>
    <div class="dl-box">
      ${quants.length ? `
      <div class="dl-row">
        <select id="hdQuant" onchange="syncDlBtn()">
          ${quants.map((q,i)=>`<option value="${i}" ${i===defIdx?"selected":""}>${esc(d.format||"GGUF")} · ${esc(q.name)} · ${fmtBytes(q.size)}</option>`).join("")}
        </select>
        <button class="primary" id="hdDlBtn" onclick="downloadQuant()">${t("下载 {sz}", {sz: fmtBytes(defQ.size)})}</button>
      </div>
      <div class="dl-hint">${t("{q} 个量化档位 · 共 {f} 个文件 · 下载到 ", {q: quants.length, f: fileCount})}<span class="mono">${esc(dir||t("未配置模型目录"))}</span>${(defQ.files||[]).length>1?t(" · 该档位为分片模型，会依次下载全部分片"):""}</div>
      ` : isGGUF(d) ? `
      <div class="dl-row">
        <span class="hint" style="flex:1">${t("该 GGUF 仓库没有登记量化列表，可以查看仓库里的全部文件手动选择。")}</span>
        <button onclick="openHubFiles(dec('${enc(d.repo)}'))">${t("查看文件")}</button>
      </div>` : `
      <div class="dl-row">
        <span class="hint" style="flex:1">${ggufSibs.length
          ? t("这是原始权重，USE 加载不了；这个模型的 GGUF 版本可以直接下载：")
          : t("这是原始权重（safetensors），魔搭上没有找到同一模型的 GGUF 版本，USE 只能加载 GGUF。")}</span>
        <button onclick="openHubFiles(dec('${enc(d.repo)}'))">${t("查看文件")}</button>
      </div>
      ${ggufSibs.length ? `<div class="sib-row">${ggufSibs.map(s=>`<button class="primary sm" onclick="openHubDetail(dec('${enc(s.repo)}'))">
        ${esc(s.repo)}</button>`).join("")}</div>` : ""}`}
      ${bulkRow}
    </div>
    ${sibRow}
    <div class="hd-section">README</div>
    <div class="md">${md(d.readme, d.repo)}</div>`;
}

function fmtParams(n){
  if(!n) return "";
  const b = Number(n);
  if(!b) return "";
  if(b >= 1e12) return (b/1e12).toFixed(1).replace(/\.0$/,"") + "T";
  if(b >= 1e9) return (b/1e9).toFixed(b/1e9 >= 10 ? 0 : 1).replace(/\.0$/,"") + "B";
  if(b >= 1e6) return Math.round(b/1e6) + "M";
  return String(b);
}

function syncDlBtn(){
  if(!hubDetail) return;
  const i = +($("#hdQuant").value||0);
  const q = (hubDetail.quants||[])[i];
  const btn = $("#hdDlBtn");
  if(q && btn) btn.textContent = t("下载 {sz}", {sz: fmtBytes(q.size)});
}

function copyRepo(repo){
  navigator.clipboard?.writeText(repo).then(
    ()=>toast(t("已复制 {repo}", {repo}), "ok"),
    ()=>toast(t("复制失败"),"err"));
}

async function downloadQuant(){
  if(!hubDetail) return;
  const q = (hubDetail.quants||[])[+($("#hdQuant").value||0)];
  if(!q) return;
  try {
    // 量化项里只有文件名，真正下载要用仓库内相对路径，先取一次文件列表对齐。
    let all = [];
    try { all = (await api("/api/hub/files?repo=" + encodeURIComponent(hubDetail.repo) + hubSrcParam(), {timeout:45000})).files || []; } catch(e){}
    const paths = (q.files && q.files.length ? q.files : [{name:q.name}]).map(f=>{
      const hit = all.find(x => x.path === f.name || x.path.endsWith("/"+f.name) || x.name === f.name);
      return hit ? hit.path : f.name;
    });
    for(const p of paths) await downloadFile(hubDetail.repo, p);
  } catch(e){ toast(e.message, "err"); }
}

// downloadAll 走插件声明的 bulk 动作：一次把仓库里的文件全部交给下载队列。
// 这里不拼每一条下载请求，也不认识「魔塔」——谁声明了 bulk 就调谁，
// 文件怎么遍历、哪些跳过都归插件，平台只负责放行和把任务挂到界面上。
async function downloadAll(){
  if(!hubDetail) return;
  const src = activeHubSource();
  if(!src || !hubCan("bulk")) return;
  try {
    const j = await api("/api/hub/plugins/" + encodeURIComponent(src.id) + "/op", {
      method:"POST", headers:{"Content-Type":"application/json"},
      body: JSON.stringify({op:"bulk", repo: hubDetail.repo}), timeout: 120000});
    const d = j.data || {};
    const ok = (d.jobs || []).length, bad = (d.errors || []).length;
    toast(bad
      ? t("已提交 {n} 个文件，{m} 个失败", {n: ok, m: bad})
      : t("已提交 {n} 个文件", {n: ok}), bad ? "err" : "ok");
    await refreshJobs();
    toggleDlPop(true);
  } catch(e){ toast(e.message, "err"); }
}

function relTime(v){
  if(v === null || v === undefined || v === "") return "—";
  if(typeof v === "string" && /^\d+$/.test(v.trim())) v = Number(v);
  let ts;
  if(typeof v === "number"){ ts = v > 1e12 ? v : v*1000; }
  else { const d = new Date(v); if(isNaN(d.getTime())) return String(v); ts = d.getTime(); }
  const diff = Date.now() - ts;
  if(diff < 0) return new Date(ts).toLocaleDateString();
  const min = diff/60000;
  if(min < 60) return Math.max(1, Math.round(min)) + t(" 分钟前");
  const h = min/60;
  if(h < 24) return Math.round(h) + t(" 小时前");
  const day = h/24;
  if(day < 30) return Math.round(day) + t(" 天前");
  const mo = day/30;
  if(mo < 12) return Math.round(mo) + t(" 个月前");
  return Math.round(mo/12) + t(" 年前");
}

function docBase(repo){ return repo ? "https://modelscope.cn/models/" + repo + "/resolve/master/" : ""; }
function escAttr(u){ return String(u).replace(/&/g,"&amp;").replace(/"/g,"&quot;").replace(/</g,"&lt;").replace(/>/g,"&gt;"); }

// README 里的相对路径（images/x.png）要拼成仓库的 raw 地址；绝对地址原样放行，非法的一律丢弃。
function docUrl(u, base){
  u = String(u || "").replace(/&amp;/g, "&").trim();
  if(/^https?:\/\//i.test(u)) return u;
  if(/^\/\//.test(u)) return "https:" + u;
  if(/^data:image\//i.test(u)) return "";              // 内联 base64 太大，直接跳过
  if(base && !/^[a-z]+:/i.test(u) && /^[\x21-\x7e]+$/.test(u)) return base + u.replace(/^\.?\//, "");
  return "";
}

// 一行里只有一个或多个图片（含被链接包住的徽章），没有别的文字。
const BADGE_ONLY = /^(?:\s*(?:<a\b[^>]*>\s*)?<img\b[^>]*>\s*(?:<\/a>)?\s*)+$/i;

// 极简 Markdown 渲染：标题、列表、代码块、行内 code、粗斜体、链接、图片、引用、表格。
// 先整体转义再按行拼装，避免 README 里的 HTML 直接进 DOM。
function md(text, repo){
  if(!text) return '<div class="hint">' + t("该仓库没有提供 README") + '</div>';
  const base = docBase(repo);
  // 整体转义后行首的 ">" 已经变成 "&gt;"，这里还原成引用前缀，
  // 否则下面按行判断时永远看不到引用行，README 里的「> 说明」会当成正文段落。
  const src = mdHTML(esc(String(text).slice(0, 60000)).replace(/\r/g, ""), repo)
    .replace(/^([ \t]*)(?:&gt;[ \t]?)+/gm, "$1> ");
  const lines = src.split("\n");
  const out = [];
  let i = 0, inCode = false, listType = null;
  const codeBuf = [];
  const closeList = () => { if(listType){ out.push(`</${listType}>`); listType = null; } };

  while(i < lines.length){
    const line = lines[i];
    if(/^\s*```/.test(line)){
      if(inCode){ out.push("<pre><code>" + codeBuf.join("\n") + "</code></pre>"); codeBuf.length = 0; inCode = false; }
      else { closeList(); inCode = true; }
      i++; continue;
    }
    if(inCode){ codeBuf.push(line); i++; continue; }
    if(/^\s*$/.test(line)){ closeList(); i++; continue; }

    let m;
    if((m = line.match(/^(#{1,6})\s+(.*)$/))){
      closeList();
      const lv = Math.min(m[1].length + 0, 4);
      out.push(`<h${lv}>${inline(m[2], base)}</h${lv}>`);
      i++; continue;
    }
    if(/^\s*\|/.test(line)){
      closeList();
      const rows = [];
      while(i < lines.length && /^\s*\|/.test(lines[i])){ rows.push(lines[i]); i++; }
      const cells = r => r.trim().replace(/^\||\|$/g,"").split("|").map(c=>c.trim());
      const body = rows.filter(r=>!/^\s*\|?[\s:|-]+\|?\s*$/.test(r));
      if(body.length){
        const head = cells(body[0]);
        out.push("<table><thead><tr>" + head.map(c=>`<th>${inline(c, base)}</th>`).join("") + "</tr></thead><tbody>" +
          body.slice(1).map(r=>"<tr>" + cells(r).map(c=>`<td>${inline(c, base)}</td>`).join("") + "</tr>").join("") +
          "</tbody></table>");
      }
      continue;
    }
    if(/^\s*[-*+]\s+/.test(line)){
      if(listType !== "ul"){ closeList(); out.push("<ul>"); listType = "ul"; }
      out.push("<li>" + inline(line.replace(/^\s*[-*+]\s+/, ""), base) + "</li>");
      i++; continue;
    }
    if(/^\s*\d+[.)]\s+/.test(line)){
      if(listType !== "ol"){ closeList(); out.push("<ol>"); listType = "ol"; }
      out.push("<li>" + inline(line.replace(/^\s*\d+[.)]\s+/, ""), base) + "</li>");
      i++; continue;
    }
    if(/^\s*>/.test(line)){
      closeList();
      // 连续引用行合成一块：逐行开新 blockquote 会把一段话拆成好几块，中间撑着大段空白。
      const buf = [];
      while(i < lines.length && /^\s*>/.test(lines[i])){
        buf.push(lines[i].replace(/^\s*>\s?/, "")); i++;
      }
      // GitHub 的提示块写法「> [!NOTE]」在魔搭 README 里很常见。不认这个语法，
      // 页面上就会原样蹦出一行 "[!Note]"。
      const am = buf.length ? buf[0].trim().match(/^\[!(NOTE|TIP|IMPORTANT|WARNING|CAUTION)\]\s*(.*)$/i) : null;
      if(am){
        const kind = am[1].toLowerCase();
        const head = am[2].trim();
        out.push('<div class="md-alert ' + kind + '"><div class="md-alert-h">' + esc(t(ALERT_NAME[kind] || "注意")) + '</div>' +
          (head ? '<p>' + inline(head, base) + '</p>' : "") + mdBlock(buf.slice(1), base) + '</div>');
      } else {
        const body = buf.filter(l => !/^\s*$/.test(l)).map(l => inline(l, base)).join("<br>");
        if(body) out.push("<blockquote>" + body + "</blockquote>");
      }
      continue;
    }
    closeList();
    // README 里的徽章常一个 <img> 占一行。GitHub 把连续的行当同一段落渲染成横排，
    // 这里逐行成段会竖着垛一串，所以把连续的纯图片行合成一段。
    const h = inline(line, base);
    if(BADGE_ONLY.test(h.trim())){
      const buf = [h.trim()];
      i++;
      while(i < lines.length){
        const nh = inline(lines[i], base).trim();
        if(!BADGE_ONLY.test(nh)) break;
        buf.push(nh); i++;
      }
      out.push('<p class="badges">' + buf.join(" ") + "</p>");
      continue;
    }
    out.push("<p>" + h + "</p>");
    i++;
  }
  if(inCode) out.push("<pre><code>" + codeBuf.join("\n") + "</code></pre>");
  closeList();
  return out.join("\n");
}

// 提示块里允许列表和段落，按行简单分块即可。
const ALERT_NAME = { note: "注意", tip: "提示", important: "重要", warning: "警告", caution: "小心" };
function mdBlock(lines, base){
  const out = [];
  let lt = null;
  const close = () => { if(lt){ out.push(`</${lt}>`); lt = null; } };
  for(const raw of lines){
    const l = raw.trim();
    if(!l){ close(); continue; }
    if(/^[-*+]\s+/.test(l)){
      if(lt !== "ul"){ close(); out.push("<ul>"); lt = "ul"; }
      out.push("<li>" + inline(l.replace(/^[-*+]\s+/, ""), base) + "</li>");
      continue;
    }
    if(/^\d+[.)]\s+/.test(l)){
      if(lt !== "ol"){ close(); out.push("<ol>"); lt = "ol"; }
      out.push("<li>" + inline(l.replace(/^\d+[.)]\s+/, ""), base) + "</li>");
      continue;
    }
    close();
    out.push("<p>" + inline(l, base) + "</p>");
  }
  close();
  return out.join("");
}

// 魔搭的 README 大量是原生 HTML（<img>、<a>、<div style>、<p style>），
// esc 之后这些标签会变成纯文本糊在页面上。这里把图片和链接还原成真标签，
// 其余标签剥掉（<br>/<p>/<div> 折成换行），既保留排版又不放进任意 HTML。
function mdHTML(s, repo){
  const base = docBase(repo);

  // <img src="..." width="133">
  s = s.replace(/&lt;img\b([\s\S]{0,3000}?)&gt;/gi, (m, a) => {
    const mm = a.match(/src\s*=\s*&quot;(.*?)&quot;/i) || a.match(/src\s*=\s*([^\s&]+)/i);
    const u = mm ? docUrl(mm[1], base) : "";
    if(!u) return "";
    const wm = a.match(/width\s*=\s*&quot;(\d+)&quot;/i);
    const w = wm ? Math.max(16, Math.min(parseInt(wm[1], 10) || 0, 720)) : 0;
    return `<img src="${escAttr(u)}"${w ? ` width="${w}"` : ""} loading="lazy" alt="" onerror="this.style.display='none'">`;
  });
  // <a href="...">文字</a>
  s = s.replace(/&lt;a\b([\s\S]{0,3000}?)&gt;([\s\S]{0,800}?)&lt;\/a&gt;/gi, (m, a, txt) => {
    const mm = a.match(/href\s*=\s*&quot;(.*?)&quot;/i) || a.match(/href\s*=\s*([^\s&]+)/i);
    const u = mm ? docUrl(mm[1], base) : "";
    return u ? `<a href="${escAttr(u)}" target="_blank" rel="noopener">${txt}</a>` : txt;
  });
  // 其余标签：换行的折成换行，剩下的丢掉
  s = s.replace(/&lt;br\s*\/?&gt;/gi, "\n")
       .replace(/&lt;\/?(?:p|div|h[1-6]|li|tr|table|section|details|summary|blockquote)\b[\s\S]{0,3000}?&gt;/gi, "\n")
       .replace(/&lt;\/?[a-zA-Z][\s\S]{0,3000}?&gt;/gi, "");
  return s;
}

function inline(s, base){
  return s
    .replace(/!\[([^\]]*)\]\(([^)\s]+)\)/g, (m, alt, u) => {
      const url = docUrl(u, base);
      return url ? `<img alt="${alt}" src="${escAttr(url)}" loading="lazy" onerror="this.style.display='none'">` : m;
    })
    .replace(/`([^`]+)`/g, "<code>$1</code>")
    .replace(/\*\*([^*]+)\*\*/g, "<b>$1</b>")
    .replace(/(^|[^*])\*([^*\n]+)\*/g, "$1<i>$2</i>")
    .replace(/\[([^\]]+)\]\(([^)\s]+)\)/g, (m, txt, u) => {
      const url = docUrl(u, base);
      return url ? `<a href="${escAttr(url)}" target="_blank" rel="noopener">${txt}</a>` : m;
    });
}

async function openHubFiles(repo){
  modal(`<div class="modal wide"><div class="modal-head"><h3>${esc(repo)}</h3>
      <span class="pill">${t("文件列表")}</span>
      <div class="right"><button class="ghost" onclick="closeModal()">${t("关闭")}</button></div></div>
    <div class="modal-body"><div id="filesBox" class="empty">${t("读取中…")}</div></div></div>`);
  try {
    await loadHubTarget();
    const j = await api("/api/hub/files?repo=" + encodeURIComponent(repo) + hubSrcParam(), {timeout:45000});
    const files = (j.files||[]).slice().sort((a,b)=> a.size - b.size);
    const gguf = files.filter(f => /\.gguf$/i.test(f.name));
    const others = files.filter(f => !/\.gguf$/i.test(f.name));
    const dir = downloadDirText();
    $("#filesBox").innerHTML =
      `<div class="hint" style="margin-bottom:8px">${t("下载目录：")}<span class="mono">${esc(dir||t("未配置"))}</span></div>` +
      `<table><thead><tr><th style="width:36px"></th><th>${t("文件")}</th><th class="mono">${t("大小")}</th><th style="width:110px">${t("操作")}</th></tr></thead><tbody>` +
      gguf.map(f => `<tr><td><input type="checkbox" class="pick" style="width:auto" checked data-file="${esc(f.path)}"></td>
          <td class="mono">${esc(f.path)}</td><td class="mono">${fmtBytes(f.size)}</td>
          <td><button onclick="downloadFile(dec('${enc(repo)}'),dec('${enc(f.path)}'))">${t("下载")}</button></td></tr>`).join("") +
      others.slice(0,8).map(f => `<tr><td></td><td class="mono muted">${esc(f.path)}</td>
          <td class="mono muted">${fmtBytes(f.size)}</td>
          <td><button class="ghost" onclick="downloadFile(dec('${enc(repo)}'),dec('${enc(f.path)}'))">${t("下载")}</button></td></tr>`).join("") +
      `</tbody></table>
      <div style="margin-top:10px"><button class="primary" onclick="downloadPicked(dec('${enc(repo)}'))">${t("下载全部勾选的 GGUF")}</button></div>`;
  } catch(e){ $("#filesBox").innerHTML = '<div class="empty">' + esc(e.message) + '</div>'; }
}
function fmtBytes(b){ if(!b) return "—"; if(b<1048576) return (b/1024).toFixed(0)+" KB"; return fmtGB(b); }

async function downloadFile(repo, file){
  try {
    const j = await api("/api/hub/downloads", {method:"POST", headers:{"Content-Type":"application/json"},
      body:JSON.stringify({source: hubSourceId, repo, file})});
    toast(t("开始下载 {f}", {f: j.file.split("/").pop()}), "ok");
    refreshJobs();
    const timer = setInterval(async () => { await refreshJobs();
      const cur = jobs.find(x=>x.id===j.id); if(cur && cur.state!=="running") clearInterval(timer); }, 1500);
  } catch(e){ toast(e.message, "err"); }
}
async function downloadPicked(repo){
  const files = [...document.querySelectorAll("input.pick:checked")].map(i=>i.dataset.file);
  if(!files.length){ toast(t("没有勾选文件"),"err"); return; }
  for(const f of files) await downloadFile(repo, f);
  closeModal();
}

async function refreshJobs(){
  try {
    const j = await api("/api/hub/downloads");
    jobs = j.jobs || [];
    renderJobs();
    renderLibDl();
    renderDash();
    watchJobDone();
  } catch(e){}
}

// 下载中的模型在库页顶部露一条，下完自动探测一次，省得手动点「探测模型」。
function renderLibDl(){
  const el = $("#libDl");
  if(!el) return;
  const run = (jobs || []).filter(j => j.state === "running");
  if(!run.length){ el.style.display = "none"; el.innerHTML = ""; return; }
  el.style.display = "grid";
  el.innerHTML = `<div class="row"><span>${t("正在下载 {n} 个模型到模型目录", {n: run.length})}</span></div>` +
    run.map(j => {
      const pct = j.total ? Math.min(100, Math.round(j.done*100/j.total)) : 0;
      const nm = String(j.file || "").split("/").pop();
      return `<div><div class="row"><span class="mono">${esc(nm)}</span>
        <span class="mono" style="flex:none">${fmtBytes(j.done)} / ${j.total ? fmtBytes(j.total) : t("未知")}${pct ? " · " + pct + "%" : ""}</span></div>
        <div class="bar"><i style="width:${pct}%"></i></div></div>`;
    }).join("");
}
// 从「下载中」变成「已完成」的那一刻，自动重扫模型库。
// 小文件可能在两次轮询之间就下完了，所以"本轮新出现且已完成"也算完成；
// 首轮只记账不触发，免得刷新页面时把历史任务当成刚下完。
let prevRunning = new Set(), prevIds = new Set(), jobsPrimed = false;
function watchJobDone(){
  const list = jobs || [];
  const run = new Set(list.filter(j => j.state === "running").map(j => j.id));
  let done = null;
  list.forEach(j => {
    if(j.state !== "done") return;
    if(prevRunning.has(j.id)) done = j;
    else if(jobsPrimed && !prevIds.has(j.id)) done = j;
  });
  prevRunning = run;
  prevIds = new Set(list.map(j => j.id));
  if(!jobsPrimed){ jobsPrimed = true; return; }
  if(!done) return;
  toast(t("下载完成 {f}", {f: String(done.file || "").split("/").pop()}), "ok");
  if($("#page-models.active")) loadLibrary(true);
}
function renderJobs(){ keepScroll(() => {
  updateDlBadge();
  if(!jobs.length){ $("#jobsWrap").innerHTML = '<div class="empty">' + t("暂无下载任务") + '</div>'; return; }
  $("#jobsWrap").innerHTML = '<div class="panel-body" style="display:grid;gap:12px">' + jobs.map(j => {
    const pct = j.total ? Math.min(100, Math.round(j.done*100/j.total)) : 0;
    const stateTxt = ({running:t("下载中"),done:t("已完成"),failed:t("失败"),canceled:t("已取消")})[j.state]||j.state;
    return `<div>
      <div style="display:flex;gap:10px;align-items:center">
        <span class="mono" style="flex:1;word-break:break-all;font-size:12px">${esc(j.file)}</span>
        <span class="pill ${j.state==="done"?"ok":j.state==="failed"?"bad":""}">${stateTxt}</span>
        ${j.state==="running"
          ? `<button class="ghost" onclick="cancelJob('${j.id}')">${t("取消")}</button>`
          : `<button class="ghost danger" onclick="deleteJobFile('${j.id}')">${t("删除文件")}</button>`}
      </div>
      <div class="bar" style="margin-top:6px"><i style="width:${pct}%"></i></div>
      <div class="hint mono" style="margin-top:4px">${fmtBytes(j.done)} / ${j.total?fmtBytes(j.total):t("未知")} ${pct?("· "+pct+"%"):""} ${j.err?("· "+esc(j.err)):""}</div>
    </div>`;
  }).join("") + "</div>";
}); }

// 左下角入口的角标：只数还在跑的任务，完成和失败的不占数字。
function updateDlBadge(){
  const b = $("#dlBadge");
  if(!b) return;
  const n = (jobs || []).filter(j => j.state === "running").length;
  b.hidden = n === 0;
  b.textContent = String(n);
}

// 下载任务浮层由左下角按钮开关；任务在任何页面都能看，不再占仓库页的版面。
function toggleDlPop(force){
  const el = $("#dlPop");
  if(!el) return;
  const show = (typeof force === "boolean") ? force : el.hidden;
  el.hidden = !show;
  if(show){ try { refreshJobs(); } catch(e){} }
}

// 点到浮层和按钮以外的地方就收起，别让它一直挡着页面。
document.addEventListener("click", e => {
  const pop = document.getElementById("dlPop");
  if(!pop || pop.hidden) return;
  if(pop.contains(e.target)) return;
  const btn = document.getElementById("dlBtn");
  if(btn && btn.contains(e.target)) return;
  pop.hidden = true;
});

async function cancelJob(id){ try{ await api("/api/hub/downloads/"+id+"/cancel",{method:"POST"}); refreshJobs(); }catch(e){ toast(e.message,"err"); } }

// 两按钮确认框：确认后执行 onYes，取消直接关掉。
function askConfirm(title, text, onYes, okText){
  modal(`<div class="modal"><div class="modal-head"><h3>${esc(title)}</h3>
      <div class="right"><button class="ghost" onclick="closeModal()">${t("取消")}</button>
      <button class="danger" id="cfmYes">${esc(okText || t("删除"))}</button></div></div>
    <div class="modal-body"><p style="margin:0;line-height:1.7">${esc(text)}</p></div></div>`);
  $("#cfmYes").onclick = async () => { closeModal(); await onYes(); };
}

// 删除这条任务下载下来的文件：目标文件 + 同目录同基线的分片（分片模型一次会下发好几段）。
async function deleteJobFile(id){
  const job = (jobs || []).find(x => x.id === id) || {};
  const name = String(job.file || "").split("/").pop();
  askConfirm(t("删除文件"),
    t("将删除 {f} 以及同目录下同名的分片文件，模型库里的这条记录随后也会消失。", {f: name}),
    async () => {
      try {
        const r = await api("/api/hub/downloads/" + id + "/delete", {method:"POST"});
        jobs = r.jobs || [];
        renderJobs(); renderLibDl(); renderDash();
        toast(t("已删除 {n} 个文件", {n: r.removed || 0}), "ok");
        if($("#page-models.active")) loadLibrary(true);
      } catch(e){ toast(e.message, "err"); }
    });
}

async function cleanJobs(){
  const before = (jobs || []).filter(j => j.state !== "running").length;
  try {
    const r = await api("/api/hub/downloads", {method:"DELETE"});
    jobs = r.jobs || [];
    renderJobs(); renderLibDl(); renderDash();
    toast(before ? t("已清理 {n} 条已完成任务", {n: before}) : t("没有可清理的任务"), "ok");
  } catch(e){ toast(e.message, "err"); }
}

async function refreshAll(){
  await refreshStatus();
  await refreshModels();
  await refreshInstances();
  refreshJobs();
}
// 页面归内核：导航、页头、语言切换都由内核壳负责，这里只回答「本页要做什么」。
// 模型详情不是独立页面，它是模型库页里的第二个视图，切它只切视图不换页。
const PAGE = document.body.dataset.page || "dash";
const PAGES = { dash: "全局面板", runtime: "运行时", models: "本地模型", model: "模型详情", hub: "模型仓库", settings: "设置" };
// 页面分属不同 USP 插件：dash/runtime/models 仍由 use-engine 承载，仓库页由
// use-hub 承载。跨插件跳转必须写死对方的内核页路径；未来模型域再拆成独立插件时，
// 只需更新这里的目标 id（或改由外壳注入）。
const PAGE_HREF = {
  dash: "/p/pl-use-engine-dash",
  runtime: "/p/pl-use-engine-runtime",
  models: "/p/pl-use-engine-models",
  hub: "/p/pl-use-hub-hub",
  settings: "/p/settings"
};

function showView(which){
  document.querySelectorAll(".page").forEach(el => el.classList.toggle("active", el.id === "page-" + which));
  if(which !== "model"){ mdlPath = ""; mdlLive = ""; }
}

function go(page, opts){
  if(page === "config") page = "runtime";
  const s = String(page || "");
  if(s === "model" || s.startsWith("model/")){
    renderModelPage(dec(s.slice(6)));
    showView("model");
    window.scrollTo({top: 0});
    return;
  }
  if(s === "models" && PAGE === "models"){ showView("models"); window.scrollTo({top: 0}); return; }
  const href = PAGE_HREF[s];
  if(href) location.href = href;
}

// 每页只拉起自己需要的数据：别的页面的元素不在本页，一律不碰。
(async () => {
  applyI18n();
  if(PAGE === "dash"){
    await refreshAll();
    refreshDashStats();
    return;
  }
  if(PAGE === "runtime"){
    await refreshAll();
    loadRuntime();
    await refreshInstances().then(() => renderRtNow()).catch(() => {});
    return;
  }
  if(PAGE === "models"){
    await refreshAll();
    loadModelDirs();
    loadDownloadDir();
    return;
  }
  if(PAGE === "hub"){
    // 仓库页跑在 use-hub 进程：不能调 use-engine 的 status/models/instances，
    // 只拉本域下载队列；来源、容器与插件列表由下面的 hub 初始化各自请求。
    refreshJobs();
    loadHubTarget();
    // 页面归容器：loadHubSources 拿到容器后才去取它包里的页面，再按结果画。
    loadHubSources();
    loadPlugins();
    const sp = new URLSearchParams(location.search);
    // 页面来自容器，晚一步到：等它挂上再填检索词，不然节点还不存在。
    for(let i = 0; i < 30 && !hubPageLoaded && activeHubContainer(); i++) await new Promise(r => setTimeout(r, 100));
    if(sp.get("gguf") === "1" && $("#hubGGUF")) $("#hubGGUF").checked = true;
    const q0 = sp.get("q");
    if(q0 && $("#hubQuery")){ $("#hubQuery").value = q0; hubSearch(); }
  }
})();// 实例轮询只属于引擎域页面：仓库页跑在 use-hub，没有 /api/instances 路由，
// 无条件轮询会持续 404 并刷后端日志。轮询节奏仍自适应加载状态。
if(PAGE !== "hub") (async function pollInstances(){
  try { await refreshInstances(); } catch(e){}
  // 运行时页的状态卡跟着实例变化走：否则切换过去时它还是上次渲染的快照，
  // 模型已经在跑却显示「没有进程」。
  const nowBox = $("#rtNow");
  if(nowBox && nowBox.offsetParent !== null) renderRtNow();
  const busy = (instances || []).some(i => i.state === "starting");
  setTimeout(pollInstances, busy ? 700 : 2000);
})();
// 下载队列角标在引擎页与仓库页都展示，两个进程都提供 /api/hub/downloads。
setInterval(refreshJobs, 3000);
// 容器与来源 6 秒对一次：在别的窗口装/删插件、或者直接删掉 plugins/<id>/，
// 界面几秒内自己跟上，不需要重启也不需要手动刷新。指纹没变就不重绘。
// 仅仓库页需要；引擎三页不轮询来源。
if(PAGE === "hub") setInterval(pollHubSources, 6000);
// 插件插槽跟同一条 6 秒节奏走；函数内部只看当前这一页，别的页面不拉。
setInterval(refreshSlots, 6000);
// 概览页的模型规模：模型库没打开过也要有数，30 秒刷一次（内部还有节流）。
setInterval(() => {
  const dash = document.querySelector("#page-dash");
  if(dash && dash.classList.contains("active")) refreshDashStats();
}, 30000);
// 心跳：6 秒内没有任何一次成功请求，就认为链路断了（后端被关掉时 refreshInstances
// 会很快报错并立即 setConn(false)，这里只兜静默失败）
setInterval(() => { if (lastOK && Date.now() - lastOK > 6000) setConn(false); }, 2000);
