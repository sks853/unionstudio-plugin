# UnionStudio Plugin

UnionStudio 的插件源码仓库。插件是独立进程，平台只负责清单校验、进程托管、端口注入与反代；
协议与清单字段以平台内核仓库的文档为准：
[插件协议](https://github.com/sks853/unionstudio/blob/main/docs/plugin-api.md)、
[插件形态与安装](https://github.com/sks853/unionstudio/blob/main/docs/plugins.md)。

本仓库与平台内核（`unionstudio`）分开维护：内核提供 `platform/plugin` 与 `platform/plugin/sdk` 两个公开包，
插件只依赖它们和标准库。

## 收录的插件

| 插件 | id | 形态 | 能力 | 说明 |
| --- | --- | --- | --- | --- |
| 探针 | `probe` | `oneshot` | `echo`、`probe.write`、`probe.selfdisable`、`plugin.admin` | 自检插件：验证握手、能力门禁与三个目录的注入。不随产品发版，装到用户机器上只用于排障 |
| 回声服务 | `echo-service` | `service` | `echo`、`stats` | 常驻插件骨架：从 `US_PORT_<NAME>` 读端口、起来后上报心跳、平台反代到 `/plugin/echo-service/` |
| HTTP 下载 | `http-dl` | `service` | `download` | 把 http/https 地址交给平台下载队列；插件不存任务、不写盘，落盘与进度由平台负责，控制台下载浮层可见 |

`kind` 只有 `oneshot` / `service` 两种；其它仓库（USE 的模型社区插件）里的 `repo-source` / `repo-container` / `app` 在本平台一律拒绝安装，写插件时不要照抄。

## 目录

```
plugins/<id>/        一个插件一个目录：plugin.json + main.go + 页面等包内资源
scripts/build.ps1    构建并打包全部插件
go.mod               构建入口：module unionstudio-plugin，replace 指向平台内核源码
```

## 构建

需要 Go 1.24 或更高，以及平台内核源码在相邻目录（默认 `../UnionStudio`）。`go.mod` 用目录替换解析 `unionstudio`，
内核源码在别处时改掉这一行：

```powershell
go mod edit -replace unionstudio=D:\path\to\UnionStudio
```

构建并打包：

```powershell
pwsh scripts/build.ps1            # 构建 + 打包
pwsh scripts/build.ps1 -NoZip     # 只构建
```

产物：

```
dist/<id>/                           可直接安装的插件目录
dist/unionstudio-<id>-<version>.zip  插件包，zip 根目录就是 plugin.json 所在目录
```

构建产物不入库；发版时把 zip 附到 Release 上。

## 安装

- 设置页「插件」→「安装插件…」，选 zip，装完立即生效。
- 接口：`POST /api/plugins/install`，`multipart/form-data`，字段名 `file`。
- 同一个 `id` 再装一次就是升级：插件的参数与停用状态保留。
- 常驻插件装完后要在插件页面填端口（`port_<name>`），平台启动前会检测占用。

不打包也能试：把编译好的可执行文件与 `plugin.json` 放进 `<shared_dir>/plugins/<id>/`，
或直接在配置里用 `plugins[]` 的 `command` / `args` 指向它。

## 写新插件的约定

- 目录名、`plugin.json` 的 `id` 与清单所在目录必须一致，只用字母、数字、`_`、`-`。
- `entry` 是包内相对路径，落盘后必须真实存在；`oneshot` 省略 `entry` 即纯页面插件。
- 常驻插件必须声明 `service.ports`，端口只从 `US_PORT_<NAME>` 读，只监听 `127.0.0.1`。
- `stdout` 只写协议帧，日志一律写 `stderr`。
- 凭据用 `config` 里的 `password` 项 + 环境变量传，不写进代码、不入库。
- 能力清单要与实际能处理的动作一致：未声明的操作，平台在起进程前就拒掉。

调试单个插件：进程只接受平台拉起，必须先注入防误启动的 `US_MAGIC_COOKIE`，否则直接退 3 并回
`{"Error":"bad magic cookie"}`。一次性插件最直接：

```powershell
$env:US_MAGIC_COOKIE = 'unionstudio-plugin-v1'
'{"v":1,"op":"describe"}' | .\dist\probe\probe.exe
```

第一行是握手行（`CoreProtocolVersion` / `Mode`），第二行才是响应；拿到
`{"ok":true,"name":"探针",...}` 即协议已通。常驻插件另外需要 `US_PORT_HTTP`，起不来时先看 stderr。

## 许可

Apache-2.0，见 [LICENSE](LICENSE)。