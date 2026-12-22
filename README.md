# 阿里云效 Codeup 独立桌面版（MyGo + 纯 Go 后端）

基于 [MyGo](https://github.com/egoist/mygo)（纯 Go、无 CGO、原生 WebView2）构建的阿里云效 **Codeup + Projex** 独立桌面工作台，与 [aliyun-yunxiao-antigravity-plugin](https://github.com/titxue/aliyun-yunxiao-antigravity-plugin) 共享配置与 Powertools 风格界面。

## 核心特性

- **单文件原生桌面应用**：纯 Go 后端 + MyGo WebView2，无 Node.js 运行时依赖，内嵌多尺寸云效图标（Windows PE 资源）。
- **无缝共享配置**：直接读写 `~/.yunxiao-plugin.env`，与 Antigravity 插件共享访问令牌、默认组织、克隆目录和开关偏好。
- **完整 Codeup + Projex 工作台**：
  - **MR 管理**：开启/已合并/已关闭筛选、30s SWR 快照缓存、跨仓同分支联动聚合、Unified Diff 预览、评审评论、一键合并/关闭/重开。
  - **需求与任务**：工作项详情（富文本自动解析）、工作流状态流转、新建与编辑任务、关联代码查看。
  - **AI 个人日报**：自动采集当日 Codeup MR、Projex 工作项与全机本地 Git 提交（自动匹配全局/仓库 Git 作者并按目录并发去重），生成结构化日报并以云效原生 `RICHTEXT` 富文本自动写入。
  - **本地仓库与 Git Worktree**：高并发全盘本地 Codeup 仓库扫描、一键克隆/更新、分支安全推送与切换、Worktree 占用检测、一键释放并切换及批量清理。
- **多引擎本地 AI 执行中心**：
  - 原生支持 **Antigravity (`agy` CLI)**（官方 `stream-json` 实时流式输出，支持抽屉内一键安装 `agy` 并复用本地 Antigravity 登录态）、**Codex CLI**、**Claude Code** 及 **仅复制 Prompt** 模式。
  - 右侧 AI 执行抽屉支持 Markdown 实时排版渲染与「渲染视图 / 原始文本」切换。

## 本地构建与运行

需要 Go 1.22+（Windows 需系统自带 WebView2 Runtime）：

```powershell
# 1. 下载依赖
go mod tidy

# 2. 运行测试
go test -v ./...

# 3. 编译 Windows 独立可执行文件（自动嵌入云效图标，无控制台黑窗）
.\scripts\build.ps1
# 或直接执行：
go build -ldflags="-H windowsgui -s -w" -o .\dist\yunxiao-desktop.exe .

# 4. 启动应用
.\dist\yunxiao-desktop.exe
```

## 开源协议

[MIT License](./LICENSE)
