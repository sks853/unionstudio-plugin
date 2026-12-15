# 变更记录

本文件遵循 [Keep a Changelog](https://keepachangelog.com/zh-CN/1.1.0/) 结构，
版本号遵循 [语义化版本](https://semver.org/lang/zh-CN/)。

## 版本与提交约定

- 仓库根目录的 `VERSION` 记 `plugins/router` 的版本，它同时是组合产品 UnionStudioNode 的产品版本：组装时两者必须相等，不一致直接失败。
- 其余示例插件（`probe` / `echo-service` / `http-dl`）各自在 `plugin.json` 里带版本，按示例演进，不跟随仓库版本。
- 含行为、界面、接口变化的批次升版本，并在本文件新增对应小节；纯文档与工程化调整记在 `Unreleased` 下。
- 提交信息首行用 `release:` / `feat:` / `fix:` / `perf:` / `docs:` / `chore:` 开头，正文写清"改了什么、为什么"。
- 提交默认只落本地；`dist/`、`*.exe`、运行期数据不入库。

## [Unreleased]

## [0.14.3] - 2026-12-16

版本对齐：router 自身代码未改，版本跟到组合产品 UnionStudioNode 0.14.3，避免组装时「VERSION 与插件清单不一致」。

### 变更

- `VERSION` 新增，取值 `0.14.3`；`plugins/router/plugin.json` 的 `version` 同步。
- `.gitignore` 补 `bin/` 与 `run/`，与其它工程口径一致。

## [0.14.2] - 2026-12-16

### 修复

- 流式响应按上游口径透传首字节（`choices[0].delta.role` 不再被改写）。
- 探活改为严格判定：上游回 4xx/5xx 一律记失败，不再把有响应当健康。
- 上游与模型的 ID 校验补齐，非法 ID 在保存时直接拒绝。

## [0.14.1] - 2026-12-14

### 修复

- 停用的上游不再参与探活；在线计数排除停用项。
- 最近请求条数改小后历史立刻收敛，不等新请求进来。
- 设置页可清除已存管理令牌；握手帧自报插件名。

## [0.14.0] - 2026-12-14

### 新增

- 网关可配绑定地址与管理令牌：回环直接放行，非回环来源需 `Authorization: Bearer <admin_token>`。
- 设置接口 `GET/POST /api/settings`、CORS 预检、`/v1/models` 与模型详情。
- 上游列表不再回显 API Key，改为 `api_key_set`。

### 变更

- 页面重写：i18n、健康语义、上游启停。

## [0.13.0] - 2026-12-14

### 新增

- 路由网关插件：按模型选上游、按并发排队、透传流式响应，自带页面与 `/api`。