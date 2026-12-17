# XFolder

面向个人工作流的多窗格文件管理器。桌面端和终端端共用 Go 目录浏览、文件操作、搜索和工作区状态。

## 下载与更新

在 GitHub Releases 选择对应平台的文件。macOS 使用 DMG，Windows 使用 `setup.exe`，Ubuntu 24.04 及兼容发行版使用 DEB，Linux Server 使用终端版 `tui.tar.gz`。发布附件提供 `SHA256SUMS.txt`。[下载最新版本](https://github.com/xrf64668/XFolder/releases/latest)

桌面端可查看当前版本、最新正式版本和更新说明。macOS 从主窗口的系统菜单「帮助 → 检查更新」进入，自 v0.7.7 起可选择「安装并重启」。XFolder 会校验下载包及应用签名，并在原安装位置替换应用，工作区和设置会在重启后恢复。安装目录需要可写。早期版本可通过 DMG 升级到支持应用内更新的版本。Windows 和 Linux 从「更多命令 → 检查更新」打开，并可下载对应的安装包。

## 构建与发布

每次优化完成后提交代码并推送到 `main`，GitHub Actions 会重新构建各平台安装包，可在对应运行的 Artifacts 中下载。发布新版本时，更新 `cmd/desktop/VERSION` 和 [CHANGELOG.md](CHANGELOG.md) 中对应的 `## vX.Y.Z` 节，再推送到 `main`。版本文件变更、推送匹配版本的 `vX.Y.Z` 标签，或在手动运行时勾选 `publish`，都会将构建结果和校验文件发布到 GitHub Releases。[构建与发布工作流](https://github.com/xrf64668/XFolder/actions/workflows/release.yml)

macOS 的 `CFBundleVersion` 在 `cmd/desktop/Info.plist` 维护。公开分发时，可在 GitHub Actions 配置 `MAC_CERTIFICATE_BASE64`、`MAC_CERTIFICATE_PASSWORD`、`APPLE_ID`、`APPLE_APP_PASSWORD` 和 `APPLE_TEAM_ID`，使 DMG 使用 Developer ID 签名并公证。账号和证书尚未配置时，工作流生成临时签名的试用映像。

## 在 Mac 上运行

需要 Go 1.26 或更新版本，以及 Xcode Command Line Tools。从 XFolder 根目录运行：

```sh
make mac-app
open -n .build/bin/XFolder.app
```

也可以指定左右窗格的起始目录：

```sh
open -n .build/bin/XFolder.app --args "$PWD" "$PWD/cmd"
```

macOS 系统菜单栏提供「文件」「编辑」「显示」「前往」「快捷启动」「工作区」「工具」「窗口」和「帮助」。「显示」可切换侧栏、打开浏览设置和配置自定义工具栏。「前往」可管理书签和服务器连接。「工具」包含比较文件夹、暂存架和命令设置。窗格布局在「窗口」菜单中切换。文件命令作用于活动窗格，复制和移动可从子菜单选择目标窗格。按 `⌘1` 到 `⌘4` 切换图标、列表、分栏和画廊，按 `⌘T` 新建窗格标签页。`⌘W` 优先关闭当前窗格标签页，其次关闭工作区标签页，只有一个标签页时关闭窗口。

双击或选中目录按 Enter 进入。每个窗格都有独立的前进、后退、上一级、主目录、刷新和隐藏项开关。点击桌面地址栏中的任一路径段可直接前往，点击其右侧 `›` 可查看子目录。空间不足时可通过 `…` 访问上层路径。

点击地址栏空白处、编辑按钮，或按 `⌘L` / `Ctrl+L` 输入路径。支持绝对路径、相对于当前窗格的路径和 `~`。输入时会建议匹配的文件夹，用方向键选择，按 `Tab` 接受并继续编辑，按 `Enter` 前往。也可以点击候选项插入路径。

将文件拖到路径段或另一窗格的文件区域，可以在确认框中选择复制或移动。将单个文件夹拖到地址栏空白处可在该窗格打开它。批量拖放在首个错误处停止，并显示已完成的数量。macOS「显示」菜单可切换地址栏显隐。「地址栏设置」保存工具按钮、显示位置、路径折叠与悬停等偏好。

macOS「文件」菜单以及 Windows 和 Linux 的顶部工具栏可在活动窗格新建文件夹、重命名、复制和移动。传输对话框会展示源目录和目标目录，确认后开始。复制提交前可取消。按住 Command／Ctrl 可切换单项选择，Shift 可连续多选。批量传输遇到首个错误时停止并报告已完成数量。

在「浏览设置 → 外观」将配色设为「深色」，点击夜间主题缩略图即可预览石墨灰、深海蓝、松林绿、暖咖棕、暮紫或墨黑。点击「保存」记住选择，按 Esc 恢复原来的外观。选择「跟随系统」时，夜间主题在系统深色模式下生效。右上角的主色可独立调整。

macOS 和 Linux 的文件右键菜单提供「移至系统废纸篓」。按 `⌘Z` 或 `Ctrl+Z` 打开文件操作日志，再选择要撤销的记录。日志保留最近 30 次操作，每次最多记录 64 项。撤销新建和复制会将对应项目保留在恢复区。撤销移动、重命名和废纸篓操作会尝试恢复原位置，遇到目标同名或项目已变化时停止。Linux 支持用户主废纸篓和具备相应写入权限的挂载卷废纸篓。[Apple FileManager](https://developer.apple.com/documentation/foundation/filemanager/trashitem%28at%3Aresultingitemurl%3A%29) · [freedesktop.org Trash 规范](https://specifications.freedesktop.org/trash/latest/)

Windows 上按 `Delete` 可确认将本机固定磁盘上的项目移入系统回收站。「文件恢复记录」可打开 Explorer 回收站并在其中还原。网络位置、移动设备和重定向项目可以使用「移至恢复区」。[Windows Shell 文件操作](https://learn.microsoft.com/en-us/windows/win32/api/shobjidl_core/nf-shobjidl_core-ifileoperation-setoperationflags)

各窗格的标签栏通过 `+` 新建标签，`×` 关闭标签。每个标签维护自己的目录、导航历史和隐藏项设置。通过目录书签可添加活动窗格的当前目录，选择书签后在当前标签打开。「工作区」可将窗格、标签和焦点保存为命名快照，也可恢复或移除已保存的快照，也可新建工作区窗口、将当前布局克隆至独立窗口或新增窗口级标签。克隆的浏览状态各自独立。

右键点击目录书签可在新标签或指定窗格打开，也可以设为当前窗格的起始位置。聚焦书签后按 `Shift+F10` 可打开同一菜单。在「命令设置」的「右键菜单」页，可编排文件菜单的命令、分组、图标和选中数量，并控制是否保留默认文件菜单。

在 Mac 上，打开「快捷启动」，新建类别为「macOS 服务」的项目，填入访达「服务」菜单中的名称。保存后可从选中文件的右键菜单调用，也可以在「命令设置」中调整其位置并选择是否收进「快捷启动」子菜单。[Apple AppKit 系统服务](https://developer.apple.com/documentation/appkit/services-functions)

保存批量重命名预置后，可从侧栏或文件右键菜单的「快速重命名」加载。选中至少两项即可预览，核对后再确认改名。「浏览设置」可隐藏这个侧栏分组。

桌面端用顶部「窗格布局」切换。除自动双窗格外，可选 12 种固定布局，包括「左一右二」。切换到较少窗格时会保留隐藏窗格的目录、标签和历史。会话和命名工作区均保存当前布局。工具栏复制或移动有多个可用目标时，确认前需选择目标窗格。

焦点在文件区时，按 `Tab` 或 `Shift+Tab` 按屏幕顺序向前或向后切换窗格，按 `Esc` 回到窗格工具。点击窗格右上角的「⋯」或在文件区空白处右击，可按方向移动或与指定窗格交换位置。`Ctrl+Shift+方向键` 可直接移动到相邻窗格。标签、目录和历史随窗格移动，顺序会随会话和命名工作区保存。

桌面端按 `⌘F` 或 `Ctrl+F` 打开活动窗格的文件名搜索。可在关键字、通配符和正则表达式间切换，并选择搜索子目录。点击结果可进入文件夹或定位文件。搜索遵循当前标签的隐藏项设置，最多显示前 1000 项。

每个桌面标签可切换列表、图标、分栏和画廊视图，并随工作区保存。状态栏的「显示设置」可为指定目录记忆视图、排序、分组和列。分栏显示上一级、当前目录和选中文件夹的内容。

窗格和画廊可预览文本、归档目录和 4 MiB 以内的常见图片及音视频。在 Mac 上可预览系统 Quick Look 支持的 PDF、Excel（含 `.xls`）等格式，按空格或点「完整预览」可打开系统预览。无法解码的二进制文件按 4 KiB 分页显示十六进制和 ASCII，并支持跳到指定偏移。

浏览设置可将共享预览放在窗口右侧或底部，也可让各窗格在底部独立预览。窄窗会暂时把右侧预览移到底部。浏览设置还可控制状态栏、目录大小计算及双击空白返回上级。空白处和文件项的右键菜单还提供新建文本或二进制模板、目录差异、哈希比较和 ZIP 操作。多选后可从右键菜单打开批量重命名或加入暂存架。批量重命名支持预览和编辑输出名称。打开侧栏暂存架，或按 Command／Ctrl+Shift+S，可确认批量复制或移动到活动窗格。

「归档设置」可记住 ZIP／7Z 格式、存储目录、单文件去扩展名、分卷、忽略规则和是否直接创建。归档密码可保存到 macOS 钥匙串、Windows 凭据管理器或 Linux 桌面会话的 Secret Service。开启自动试密码后，浏览归档窗口和解压可逐一尝试已保存的密码。手动输入或选择命名密码时只使用该密码。

创建和解压默认保留原件。归档设置可选择成功后移至恢复区，当前操作也可单独调整。在「文件恢复记录」可以找回原件。部分提取和分卷解压会保留源包。创建归档遇到同名目标时会停止。桌面端解压遇到同名文件或文件夹时会先询问是否覆盖或合并。确认后只替换同名文件，其他文件保留。批量解压时，取消当前压缩包会继续处理下一个。

「比较文件夹」可为固定目录对保存同步预置。生成差异后，核对所选动作并确认执行。替换旧文件会保留恢复副本。右键可在编辑器打开普通文件。

点击「终端」在窗口底部打开当前窗格目录的交互式 Shell。右键文件夹或书签可在对应目录启动，右键文件则进入所在目录。点击「+」新建会话，拖动上边缘调整高度，点「⌄」收起并保留会话。底部状态栏「终端」显示会话数，点击可恢复上次使用的标签或再次收起。长标签和多标签可在终端栏内横向滚动。点击标签上的「×」结束该会话，右侧工具栏的「×」结束当前会话。全部关闭后点击底部「终端」可在当前目录新建会话。退出 XFolder 会关闭全部内置终端。每个窗口最多同时保留 12 个会话。需要另用外部终端时，可在浏览设置中填写应用路径，右键选择「在外部终端打开」。

「Spotlight」在 macOS 查询系统索引。「命令设置」可添加工具栏操作、右键命令和应用内快捷键。服务器面板支持 SFTP 与 HTTPS WebDAV，SFTP 首次连接或保存时可以手填主机指纹，也可以留空，等弹窗显示后与管理员提供的指纹核对。已保存的指纹不匹配时会中止连接。服务器面板可停靠并与本地窗格互拖。已配置的 rclone 连接支持浏览、下载及上传为独立副本。带强 ETag 且支持 Range 的 WebDAV 下载可以续传。

连接后在同一窗口浏览本地和服务器目录。左栏对应当前本地窗格，右栏浏览远程目录，窄窗口改为上下排列。选中单个普通文件后点「上传」或「下载」，也可拖到另一栏。「更多操作」保留文本预览、移动、暂存架和跨服务器传输。

SFTP 服务器允许交互式 SSH 会话时，点「Shell」可在底部打开远程终端。终端使用已验证的连接，从服务器账户的默认目录启动，文件栏切换目录不改变终端工作目录。收起终端或关闭文件窗口可保留会话，终端栏的关闭按钮结束 Shell，「断开」会同时结束文件和终端连接。

在 SFTP「主机」栏粘贴 `user@host`、`ssh -p 22 user@host` 或 `scp -P 22 user@host:~/file ./` 可填入连接信息，粘贴命令不会执行或传输文件。选择「公钥登录」后可导入或粘贴一行 OpenSSH 公钥，点击「保存配置」即可随服务器保存。服务器账户需要事先授权该公钥。本机选择对应的私钥文件，或使用已加载该密钥的 SSH Agent（通过 `SSH_AUTH_SOCK` 连接）。指定公钥后仅使用匹配的密钥。配置里只保存公钥和私钥路径，私钥口令可选存入系统凭据库。

内建 ZIP 和 TAR 系列支持，7Z 浏览、加密及分卷使用系统可用的 7-Zip，LZ4 使用系统可用的 lz4。

可为服务器设置图标。使用 SSH Agent、无需口令的 SSH 私钥或已配置的 rclone 时，可指定一个启动连接，也可从侧栏打开并连接指定服务器。连接面板中的 UTF-8 预览最多显示 32 KiB，预览内容仅在内存中，可随时清空。

## 在终端运行

```sh
make tui
.build/bin/xfolder-tui "$PWD" "$PWD/cmd"
```

`Tab` 切换窗格，`↑` / `↓` 选取项目，`Enter` 进入目录，`←` / `→` 浏览历史，`Backspace` 返回上一级，`Ctrl+L` 输入路径，`H` 切换点号开头的项目，`F5` 刷新，`Q` 退出。

`Space` 标记当前项目，`Esc` 清除标记。

`N` 新建文件夹，`R` 重命名，`C` 复制到另一窗格，`M` 移动到另一窗格，`D` 移至恢复区，`X` 移至系统废纸篓，`U` 提示撤销最近的可撤销操作。`Enter` 确认，输入名称时可用 `Ctrl+U` 清空，`Esc` 关闭确认或取消尚未提交的复制。

`T` 新建标签，`[` / `]` 切换当前窗格的标签，`W` 关闭当前标签。`B` 打开目录书签，`S` 打开已保存的工作区。在列表中按 `+` 添加或保存，`Enter` 打开，`Delete` 移除，`Esc` 返回。

`Ctrl+F` 打开窗格搜索，`F2` 切换匹配方式，`F3` 切换子目录搜索，方向键选择结果，`Enter` 定位，`Esc` 关闭。

`make linux-tui` 生成 `xfolder-tui-linux-amd64` 和 `xfolder-tui-linux-arm64`，均位于 `.build/bin/`，可按服务器架构复制并通过 SSH 终端运行。

`make windows-desktop` 构建 Windows amd64，`make windows-arm64-desktop` 构建 Windows ARM64。产物在 `.build/bin/`，运行需要 WebView2。Linux 桌面在目标系统使用 `make desktop`、GTK3 和 WebKitGTK。使用 WebKitGTK 4.1 的系统传入 `DESKTOP_TAGS=webkit2_41`。系统废纸篓的桌面入口使用 GIO 和支持 `trash:///` 的系统文件管理器。[Wails 平台依赖](https://v2.wails.io/docs/gettingstarted/installation/)

在 Linux 上使用 `make linux-desktop-package DESKTOP_TAGS=webkit2_41`，可在 `.build/bin/` 生成包含程序和桌面启动项的 tar.gz。Linux 全局快捷键需要支持 GlobalShortcuts 的桌面门户。把包内的 `bin/xfolder` 放到 `PATH` 包含的目录，并将 `share/applications/dev.xfolder.Desktop.desktop` 放到 `~/.local/share/applications/`，使系统能识别 XFolder 的应用标识。GNOME 下默认请求 GTK 客户端窗口装饰。

## 移动端构建

`make ios-simulator` 使用 Xcode 生成 `.build/bin/XFolder Mobile.app`，面向 Apple Silicon 的 iOS 模拟器。iPhone 可切换两个窗格，iPad 可并排显示。通过「位置」授权系统文件夹。

`make android-apk ANDROID_SDK_ROOT=/Android/SDK` 使用 JDK 和 API 35 SDK 生成 `.build/bin/XFolder-Mobile-debug.apk`。支持应用私有文件夹、系统存储授权、长按多选和暂存架，应用私有目录与可写的系统文档提供方可复制和移动。调试产物使用项目内调试密钥。iOS 真机构建使用 `make ios-device` 并传入 `IOS_SIGN_IDENTITY`、`IOS_PROVISIONING_PROFILE` 和 `IOS_ENTITLEMENTS`。Android 正式签名使用 `make android-release` 并传入 `ANDROID_KEYSTORE` 和 `ANDROID_KEY_ALIAS`。

## 会话保存与恢复

桌面端和终端端共享会话、书签和命名工作区。默认在重启时恢复最近提交的会话。桌面浏览设置可改为新会话或启动指定工作区，也可启用临时会话。临时改动只保留到退出，手动保存的工作区仍可恢复。启动命令指定目录时，会选中对应窗格已有的同路径标签，或新开一个标签。

桌面端从 v0.5.0 起将布局和额外窗格写入状态格式 v2，可直接读取旧双窗格状态。使用同一状态文件时，将桌面端和终端端一起升级到当前构建。终端界面仍展示前两个窗格，写入状态时会保留桌面布局与其他窗格的数据。

XFolder 内的构建默认写入 `.build/state.json`，独立安装的程序使用系统的用户配置目录。需要将状态隔离时，可在位置参数前指定 `--state /绝对路径/state.json`。多个实例可共用同一文件，书签与命名快照的修改按文件锁提交，自动会话以最近成功写入的实例为准。

目录移动、删除或暂时不可读时，恢复会保留原路径并显示最近可读的上一级目录。桌面端可点「重试」或「使用当前目录」，终端端对应 `F5` 或 `A`。在确认或重新导航之前，回退目录的文件操作需要先解除回退状态。原路径仍会保留在书签和已保存的工作区里。无法解析的状态文件或尚不支持的版本会提示错误并保留原文件。

## 文件操作规则

- 新建、重命名、复制和移动遇到同名项目时停止。复制完整写入目标盘的临时目录后再独占提交。失败或提交前取消时清理临时文件，清理失败时显示其路径。两个窗格在操作结束后刷新。
- 同盘移动直接重命名。跨盘移动在目标副本提交后，将原件放进源目录中的 `.xfolder-recovery-*` 并显示位置。原件包含原文件系统的元数据，可从源窗格显示隐藏项后找回。原件归档失败时会报告部分成功，目标副本仍可使用。
- 复制和跨盘移动支持普通文件和目录，包括目录中的隐藏项。复制保留基本权限与修改时间，复制符号链接时保留链接本身，遇到不支持的特殊文件时停止。macOS／Linux 普通文件复制受支持的扩展属性。Windows 11 ARM64 已在 NTFS 上验证替代数据流和受保护的访问控制列表。
- 系统或文件系统需要支持独占重命名。同卷上若文件系统将大小写变体视为现有名称，当前会按冲突处理。 [Apple](https://developer.apple.com/documentation/foundation/urlresourcekey/volumesupportsexclusiverenamingkey) · [Linux](https://www.man7.org/linux/man-pages/man2/renameat2.2.html) · [Windows](https://learn.microsoft.com/windows/win32/api/winbase/nf-winbase-movefileexw)

## 项目目录

```text
XFolder/
├── cmd/
│   ├── desktop/         Wails 入口、macOS 包元数据、桌面界面
│   ├── tui/             终端入口、按键和屏幕绘制
│   └── mobile/          iOS 和 Android 原生客户端
├── internal/browser/    浏览、窗格标签、书签和工作区状态
├── internal/fileops/    独占提交、复制暂存和跨盘恢复
├── internal/remote/     SFTP、HTTPS WebDAV 及可选 rclone 接口
├── Makefile             构建与检查入口
└── go.mod / go.sum      依赖与校验信息
```

`make check` 检查 Go 源码能否编译。构建产物、模块缓存和编译缓存统一放在 `.build/`。

隐藏项识别点号文件以及 macOS／Windows 文件属性，可设作用范围并单独过滤 `.DS_Store`。
