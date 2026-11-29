# 三分架构 · 分期开发进度

## 2.0.2 九项修复 — 已完成

1. **DONE** macOS 安装包命名与 Windows/Linux 不一致（缺 desktop）
   - 当前行为：GitHub Actions 出的 mac dmg 名为 `ezharness-<版本>.dmg`，另两平台是 `ezharness-desktop-v<版本>-setup.exe` / `ezharness-desktop-v<版本>.AppImage`。
   - 预期：三平台安装包统一带 `desktop`。
   - 解决方案：`desktop/electron-builder.yml` 增加 `dmg.artifactName: ezharness-desktop-v${version}.dmg`，三平台统一为 `ezharness-desktop-v*` 命名。

2. **DONE** tui 启动落在旧会话
   - 当前行为：`ezharness` 直接进入当前活动分支，看到上次聊天记录。
   - 预期：启动即新会话（空分支）。
   - 解决方案：`cmdTUI` 启动时检查活动分支：已有消息且未在跑轮就新建分支并重取 bootstrap；已是空分支或正在跑轮则沿用（打开 tui 可能是为了看运行中的轮）。

3. **DONE** Windows 开机自启动拉起的是 tui 不是 desktop
   - 当前行为：登录项指向旧版 `ezharness.exe`；2.0 起该文件名是 CLI，无参启动进 TUI。
   - 预期：开机自启动拉起桌面端 `ezharness-desktop.exe`。
   - 解决方案：win 登录项显式写 `path: process.execPath`；桌面启动时 `repairAutoLaunch()` 把已启用的登录项按当前 `ezharness-desktop.exe` 重写，并扫描登录项清单，把仍指向旧 `ezharness.exe`（现为 CLI）的用户级项迁移到桌面端。

4. **DONE** tui 执行中发消息，同一条用户消息显示两遍
   - 当前行为：运行中发送会打断旧轮，旧轮 `turn_end` 清掉本地回显标记，新轮 `loop_start` 再补一条用户行。
   - 预期：只显示一条。
   - 解决方案：打断旧轮的 `turn_end` 不再清 `echoUser`，保留给紧随其后的新轮 `loop_start` 匹配；新增 `TestInterruptKeepsEcho` 覆盖。

5. **DONE** desktop 运行中提示两处重复且导致布局跳动
   - 当前行为：时间线左下角「xxx 执行中 · 第 N 轮」与输入框上方「xxx 执行中…（点击 ⏹ 终止）」并存；输入框上方的提示随工具出现/消失，布局跟着变。
   - 预期：只保留一处；运行期间始终显示「执行中 · 第 N 轮」，只换正在做的事的描述；运行提示里不出现终止文案。
   - 解决方案：删掉输入框上方的重复运行提示；时间线运行行改为整轮 `store.busy` 期间常驻，统一「执行中 · 第 N 轮 · 正在…」，只换描述，运行提示里不再带终止文案；输入区高度不再随工具起落变化。

6. **DONE** tui Windows 滚轮不滚动；Shift+Tab 切错档位
   - 当前行为：未开鼠标捕获，Windows 下滚轮无响应；Shift+Tab 循环思考强度。
   - 预期：滚轮滚动会话；Shift+Tab 循环审批力度。
   - 解决方案：开启 `tea.WithMouseCellMotion()` 并处理滚轮事件（±3 行）；Shift+Tab 改为 `cycleApprove` 循环「跟随安全 / 无审批 / 全审批」，`/permissions` 复用同一档位表；帮助文案同步。
7. **DONE** 多个页面未满宽、卡片无限向下拉伸（尤其多媒体页）
   - 当前行为：`.page > *` 全局限宽 624px，Tools/回调 1080，多媒体配置 980；多媒体左右两卡按内容高度，底部不齐。
   - 预期：页面内容满宽；多媒体左右卡片等高、底部对齐、卡片拉高。
   - 解决方案：`app.css` 去掉 `.page > *` 的 624px 限宽；删除 Tools/回调 1080 与多媒体配置 980 的页级上限；多媒体页改满高 flex 布局，左右卡片 `align-items: stretch` 等高、底边对齐，任务列表内部滚动，空态垂直居中；窄屏退回单列自然高度。
8. **DONE** supper_url 文件夹卡无名、未垂直居中、点击走系统资源管理器
   - 当前行为：尾斜杠目录 `fileBaseName` 为空；`fcard` 为 `vertical-align: top`；点击目录交给系统打开。
   - 预期：文件夹显示目录名；卡片与文本垂直居中；优先在右侧资源抽屉打开。
   - 解决方案：目录路径先去尾斜杠取名并直接渲染文件夹卡；`fcard` 改 `vertical-align: middle`；meta 确认为目录时补 `data-ftype="dir"`；点击走新增的 `store.openDirAt`——打开右侧资源抽屉并让目录树切到该目录（弹出窗口经 `dir` 信号转发）。
9. **DONE** 浏览器 screenshot 经常 30s 超时，重试又很快
   - 当前行为：core 侧默认 30s 桥超时与 desktop 内部等待/首帧护栏（waitIdle 10s + 截图 20s + 重试）叠加，内部还没收口就被 core 判超时；未上屏首帧慢时首截必挂。
   - 预期：截图稳定，失败时给出明确原因而不是笼统 30s 超时；重试快。
   - 解决方案：core 截图桥超时改为「等待上限 + 30s」余量，不再与桌面端内部 10s+20s 的等待/护栏叠加后抢先报 30s；desktop 改为「先挂上屏再等加载」——等待期间视图持续合成首帧，不再等完才挂、挂上立刻截；单次截图护栏 20s→8s，兜底 `capturePage` 加 4s 护栏，未上屏首帧等待 120ms→300ms，标签关背景节流（`setBackgroundThrottling(false)`）；失败信息带「打开浏览器抽屉或切到该标签后再试」。
