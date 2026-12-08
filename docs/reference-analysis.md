# QSpace Pro 静态分析与 XFolder 架构

## 样本与取证范围

`References/Contents` 是 QSpace Pro 的应用包。`Info.plist` 声明版本 `7.0.4.023`、构建号 `559`、Bundle ID `com.jinghaoshe.qspace.pro`。主程序为 `arm64` / `x86_64` 通用 Mach-O，SHA-256 为 `d3540d89163c51c26e3a31a78003743d6cb26a3f021d4e1d66a86fa07b97a5aa`。

静态证据来自应用清单、AppleScript 字典、界面归档、简体中文资源和 `arm64` 架构的 Mach-O 链接与类元数据。依赖和入口可用于识别功能边界。具体执行顺序、失败与撤销语义、归档格式覆盖及各协议的行为仍需逐模块实测。本轮未启动参考应用。公开指南用于交叉核对产品能力，其内容可能随版本更新。[QSpace 用户指南](https://qspace.awehunt.com/zh-cn/guide.html)

| 证据 | 包内位置或查询 | 能确认的内容 |
| --- | --- | --- |
| E1 | `Contents/Info.plist`，REA `ev_1bf6dd6ff2ee864ac5a79b0e1805123581639b8ed4ab0bf33a7174ad3fc5d9d8` | 应用身份、文件类型、URL Scheme、macOS Services、脚本字典和特权辅助程序声明。 |
| E2 | `Contents/Resources/QSpace.sdef` | 窗口、窗格、窗格标签、当前目录、选择和暂存项目的可脚本化对象。`duplicate` 和 `move` 支持提供目标，并声明返回 URL 文本。 |
| E3 | `Contents/Resources/Base.lproj`、`Contents/Resources/zh-Hans.lproj`，REA 解码记录 `ev_e1b23ceee01c2956f3835c504c5bbfb0926a664259875e6175e78a1e209b7b24` | `Localizable.strings` 含 1,990 个键，`MainMenu.strings` 覆盖文件与视图入口。REA 采样解码至多 64 个 Interface Builder 归档。 |
| E4 | `otool -arch arm64 -L` 和 `otool -arch arm64 -ov`，目标为 `Contents/MacOS/QSpace Pro` | 链接 AppKit、QuickLookThumbnailing、Security 等原生框架。Swift 类名包含 `JHSWorkspaceMainViewController`、`JHSPaneTabGroupManager`、`JHSFileOperationRecordGroup` 和 `JHSFolderSyncProgressController`。 |
| E5 | `Contents/PlugIns/*/Contents/Info.plist`、`Contents/Library/`、`Contents/Frameworks/` | Finder Sync 扩展、分享扩展、登录项、特权辅助程序和随包第三方框架。辅助程序的具体权限与行为待核实。 |

## 功能模块

| 模块 | 样本中的组成 | XFolder 交付安排 |
| --- | --- | --- |
| 工作区、窗格、标签页 | `JHSWorkspaceMainViewController`、`JHSPaneTabGroupManager`；字典区分原生窗口标签和窗格内标签。菜单有同步浏览、视图配置与列表、图标、分栏、画廊模式。E2–E4。[工作区](https://qspace.awehunt.com/en-us/guide/workspace.html) · [多窗格](https://qspace.awehunt.com/en-us/guide/multi-pane.html) | 第 1 阶段先完成双窗格目录导航。第 3 阶段加入窗格标签、书签、工作区保存和恢复。 |
| 文件操作、冲突、任务 | 菜单有复制、剪切、粘贴、重命名、废纸篓和撤销。包内含 `JHSFileOperationConflictWindowController`、`JHSTaskListViewController` 与操作记录类。E2–E4。 | 第 2 阶段已实现新建、重命名、跨窗格复制和移动，以及确认、取消和冲突反馈。废纸篓按各端能力接入。 |
| 搜索、预览、属性 | 搜索控制器、Quick Look 链接、`JHSFileInfoController`、`JHSFileHashController`。菜单提供查找、快速查看、简介。E1、E3、E4。 | 第 4 阶段优先做可移植的按名称搜索、属性和 SHA-256。桌面端再按平台接入预览。 |
| 暂存架、批量重命名、归档 | 独立控制器和设置资源。暂存架另有系统分享扩展，批量重命名有预设和日志资源。E1、E3、E5。[扩展功能](https://qspace.awehunt.com/zh-cn/guide.html) | 第 4 阶段从跨窗格暂存开始，逐个加入重命名预览、ZIP 浏览和解包。 |
| 目录比较与同步 | `JHSFolderSyncController` 及过滤、预设、进度资源。公开指南说明单向与双向更新规则。E3、E4。[文件夹同步](https://qspace.awehunt.com/en-us/guide/folder-sync.html) | 第 5 阶段先产出可审阅的差异和操作计划，再接入执行。 |
| 服务器和云盘 | `JHSServerConnSettingsView`、SFTP/FTP URL 声明、随包 Dropbox、MSAL、Google API、SMB 框架和连接设置。公开指南列出系统挂载与内建连接。E1、E3、E5。[服务器连接](https://qspace.awehunt.com/zh-cn/guide/extension-server-connections.html) | 第 6 阶段从 SFTP 开始，根据个人使用场景扩展协议。 |
| 平台集成与定制 | Finder Sync、分享菜单、登录项、AppleScript、快捷启动、热键、主题和配置导入导出。E1–E5。 | 按操作系统与实际需求逐项加入。首版桌面界面和资源为独立设计。 |

参考应用的对象层次可以从脚本字典直接读出。窗口承载窗格，窗格拥有激活的目录，也可拥有自己的标签页。它解释了为什么布局和目录导航需要分离，也为后续工作区恢复提供了建模依据。暂存项目以独立对象对外开放，适合在 XFolder 中实现为独立列表。原程序内部如何持久化这些对象，包内证据暂时无法确定。

## XFolder 代码边界

```text
cmd/desktop (Wails + HTML/CSS/JS) ────┐
                                     ├── internal/browser ── internal/fileops ── Go 和系统文件 API
cmd/tui (tcell，SSH/本地终端) ───────┘
```

桌面进程通过 Wails 本地绑定调用 Go，界面文件编译进可执行程序。终端进程直接调用同一核心。`browser.Pane` 持有目录快照和历史，只在成功读取目标目录后更新状态。选中行、滚动位置、布局和键盘交互由入口各自管理。桌面框架提供 macOS、Windows 和 Linux 桌面入口；Linux Server 使用无 CGO 的终端构建。[Wails 平台依赖](https://v2.wails.io/docs/gettingstarted/installation/) · [Wails 静态资源](https://wails.io/docs/howdoesitwork) · [tcell](https://github.com/gdamore/tcell)

文件操作由 `internal/fileops` 执行。工作区验证发起操作时的窗格版本和选中项目，并将操作结果和刷新后的目录列表交给两端。工作区持久化将保存位置和布局。远程连接进入实现后再定义适配器接口，以实际需要的能力为准。个人定制功能放入相应模块，两端按需暴露入口。

## 阶段验收

1. **本地目录浏览**。两端展示同一目录结果。左右窗格的路径、历史和点号文件显示独立。无效路径后继续浏览。macOS 有可打开的应用包，Linux Server 有可构建的终端程序。
2. **本地文件操作**。新建目录、重命名、跨窗格复制和移动。验收覆盖同名冲突、移动目录到自身子目录、取消、写入失败、跨文件系统移动和两窗格刷新。跨文件系统移动确认目标完整后再处理原件。
3. **工作区与快捷导航**。已实现独立窗格标签、目录书签、命名快照和自动会话恢复。验收覆盖目录移动或删除、应用重启和状态格式保护。
4. **日常工具**。按名称搜索、文件属性、SHA-256、暂存、重命名预览和 ZIP。每个工具单独交付。批量重命名验收覆盖结果重名和名称互换；解包验收覆盖目标目录边界和写入失败。
5. **目录比较与同步**。先查看和审阅差异，再执行选定操作。同步测试覆盖时间戳、大小、内容比较与单侧变更。
6. **远程连接与平台集成**。先为 SFTP 实现浏览与传输。分别在 Windows 和 Linux 桌面验证窗口、路径、文件操作与打包，并按实际用途实现系统预览和废纸篓。

个人功能在需求明确时插入对应阶段。新模块沿用现有两个入口和单一构建文件，避免重复维护各端的文件逻辑。
