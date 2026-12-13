module unionstudio-plugin

go 1.24

require unionstudio v0.0.0

// 插件通过平台公开包 unionstudio/platform/plugin(/sdk) 编译，平台源码不发布到代理，
// 因此用目录替换指向本地内核仓库。内核与插件仓库默认同级：
//   D:\code\code\go\UnionStudio
//   D:\code\code\go\UnionStudioPlugin
// 平台源码在别处时改这一行，或执行：go mod edit -replace unionstudio=<平台源码路径>
replace unionstudio => ../UnionStudio