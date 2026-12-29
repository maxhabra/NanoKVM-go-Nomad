# NanoKVM-Go Nomad

[English](README.md) · [下载构建版本](https://github.com/maxhabra/NanoKVM-go-Nomad/releases/latest) · [安装方法](#安装-nomad) · [摄像头设置与校准](docs/remote-webcam.md) · [更新记录](CHANGELOG.md) · [MCP 改进](#mcp-改进)

## 关于 Nomad

Nomad 是 Sipeed NanoKVM-Go 的一个分支，面向外出时仍需使用固定工作站的数字游民。把 **NanoKVM Go+** 留在工作站旁，即可在旅途中用浏览器查看并操作工作站。视频也可以反向传输：在工作站上参加会议时，可以使用随身笔记本或手机上的摄像头。

本仓库提供适用于 **Go+（固件 v1.0.10）** 的源代码和离线更新包。以下列出相对于 Sipeed 0.2.7 的变化。[Sipeed 官方项目](https://github.com/sipeed/NanoKVM-Go)

## 新功能

- **USB 摄像头共享。** 工作站可以把浏览器端的摄像头当作 720p USB 摄像头使用。传输会适应上行带宽，菜单中可查看实时数据。
- **目标键盘布局。** 控制台的粘贴功能与 MCP 文本输入支持 11 种布局，包括加拿大法语、加拿大多语言标准和微软拼音。
- **[增强兼容性](#增强兼容性)。** 控制台粘贴和 MCP 可替换当前键盘布局无法输入的常见标点和空格。全部 11 种布局均默认启用此功能。
- **USB 端点管理。** 可以查看 Go+ 的七个 USB IN 端点还有几个可用。鼠标默认使用一个端点。

## 改进

- **[键盘输入](#键盘与-mcp)。** 加拿大多语言标准布局现在可以直接输入弯引号、`œ` 和更多带重音的字母。若仍有无法输入的字符，Nomad 会在发送按键前列出所有这些字符的 Unicode 码位。
- **菜单栏。** 单击图标执行常用操作，悬停可打开更多选项。图标颜色反映运行状态。只读预览、裁剪和 EDID 选择集中在 Screen 菜单。
- **连接时自动启用。** 每个浏览器可以分别设置连接后是否启用声音播放、麦克风共享、摄像头共享和鼠标抖动器。
- **[鼠标抖动器](#鼠标抖动器)。** 空闲时的移动间隔从 30–60 秒延长到 **60–90 秒**。即使所有查看器都已断开，指针也只会轻微移动，不再沿长曲线移动。可在菜单栏设置、暂停或继续倒计时。
- **MCP 鼠标控制。** [在当前位置点击](docs/mcp-usage.md#click_mouse)和[滚动](docs/mcp-usage.md#scroll_mouse)时，MCP 会使用当前启用的 USB 鼠标。若仅启用绝对定位鼠标，先用 `move_mouse` 定位一次。只要指针仍在原处，MCP 就能继续使用该位置。
- **显示配置。** 原有的五种显示模式现在各自对应一个显示器型号。所选 EDID 同时提供型号和时序。
- **USB 设备名称。** 高级设置可单独指定摄像头和 USB 配置名称。复合设备、音频、存储和摄像头均有更新后的默认名称。
- **离线更新。** 一个 Nomad 更新包即可安装应用程序和配套的摄像头内核。控制台和更新页均显示 Nomad 构建版本。

## MCP 改进

### Windows 实测对比（构建版本 #2 与 #3）

**Codex 完成差旅报销单的时间缩短了 73 秒，MCP 调用减少了 30 次。** 它用计算器核对余额，在记事本中编辑报销单，最后取消了“另存为”。两次测试均得到正确结果，全程无需用户干预。

在构建版本 #3 中，**20 张截图中有 19 张**通过 [`observe`](#mcp-视觉反馈) 随操作一起返回。只有最初查看桌面时需要单独截图。Codex 为这 19 次操作都选择了固定延时。

| Windows 任务 | 构建版本 #2 | 构建版本 #3（MCP v1.4.1） | 变化 |
| --- | ---: | ---: | ---: |
| 总耗时 | 4 分 22 秒 | **3 分 09 秒** | −27.9% |
| MCP 调用累计耗时（客户端计时） | 141.001 秒 | 97.283 秒 | −31.0% |
| MCP 调用次数 | 54 | **24** | −55.6% |
| 单独截图请求次数 | 26 | **1** | −96.2% |
| 失败调用次数 | 2 | 0 | −2 |
| 模型 token 总数（含缓存输入） | 1,753,331 | **1,379,759** | −21.3% |
| ↳ 命中缓存的输入 | 1,686,523 | 1,312,747 | −22.2% |
| ↳ 未命中缓存的输入 | 63,725 | 64,334 | +1.0% |
| ↳ 输出 | 3,083 | 2,678 | −13.1% |

Codex 累计统计了截至最后一次计时的所有模型请求，不包括撰写测试报告的过程。减少的 token 几乎全部来自命中缓存的输入。实际费用取决于服务商的缓存定价。

[完整流程测试与耗时明细](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/22#issuecomment-8190768318) · 两个版本分别在不同的 4K 工作站上测试一次，模型和推理强度相同。两次指定输入的文本相差一个词，构建版本 #3 还沿用了“查找和替换”中已有的内容。

### 工具发现

精简服务器指令和工具说明后，原有的 15 个常驻工具全部保留。在[另一组本地测试](docs/mcp-discovery.md#local-model-choices)中，Qwen3-1.7B 分别处理了 13 个任务。同时提供服务器指令和工具列表时，从 MCP v1.4.0 到 v1.4.1，平均提示词 token 数从 5,630 降至 5,034，**减少 10.6%**。只提供工具列表时，模型选对下一步操作的次数从 7 次提高到 **11 次**。[测试提示词与工具选择记录](docs/mcp-discovery.csv)

### 单项工具测试

除标明为模拟测试的项目外，以下时间均为局域网内 NanoKVM Go+ 连接 4K 桌面时测得的中位数。

- **[HTTPS 连接复用](docs/mcp-usage.md#optional-python-stdio-bridge)** 让后续 4K 截图耗时减少 **46%**（561 → 303 毫秒），640 × 176 局部截图耗时减少 **64%**（439 → 160 毫秒）。
- **[操作后视觉反馈](#mcp-视觉反馈)** 随操作返回 480 × 70 的局部截图，验证从**两次调用减至一次**，耗时从 802 降至 519 毫秒。
- **操作后返回局部截图**让打开对话框、输入文字和点击的完整流程从 **7 次调用减至 4 次**，耗时减少 27%，JPEG 数据量减少 72%。
- **[按像素点击](docs/mcp-usage.md#click_mouse)** 使用返回截图的像素坐标，**100 次全部命中目标**，7 次无效请求均未发送鼠标输入。
- **[变化检测](docs/mcp-usage.md#compare-a-region-before-and-after-input)** 识别了 **18 次对话框变化**，5 次对照测试均无误报。
- **[等待画面稳定](docs/mcp-usage.md#wait_for_screen)** 让模拟测试中首次响应就显示完整对话框的次数从 20/60 增至 **60/60**，客户端调用次数减半。
- **流式 JPEG 比较**将静止 4K 画面的响应时间从 **2,311 降至 635 毫秒**。优化后 20 次均确认画面稳定，原版 5 次均超时。
- **超时画面验证**保留输入结果，最终 **20 次** Ctrl+O 测试均返回正确的对话框画面，包括 2 次未能在两秒内确认稳定的情况。
- **[输入恢复](#mcp-输入恢复)** 支持查询进度、取消和安全重试。实际断线后，在输入期间和完成后分别重试，记事本中仍只有 **1,024 个字符**。
- **[会话恢复](docs/mcp-usage.md#optional-python-stdio-bridge)** 在响应丢失且会话过期后恢复读取，桥接程序**没有重复执行**点击、快捷键或粘贴。
- **[工具指引](docs/mcp-usage.md#tool-discovery-and-client-refresh)** 让本地模型在必须选择工具时，选择全屏截图进行恢复的次数从 0/12 增至 **12/12**。

**测试与基准结果**

- **输入与截图** · [点击](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/21#issuecomment-7924893626) · [视觉反馈](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/21#issuecomment-7926761237) · [裁剪与完整流程](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/21#issuecomment-7927887337) · [P0 汇总](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/21#issuecomment-7928660251) · [工具发现](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/22#issuecomment-8038670515) · [输入与模型测试](docs/mcp-typing-recovery.md)
- **P1.4** · [输入恢复](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/23#issuecomment-8039607859) · [客户端指引](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/23#issuecomment-8040119366) · [代码审查](https://github.com/maxhabra/NanoKVM-go-Nomad/issues/23#issuecomment-8041401947)
- **画面等待** · [初始测试](docs/mcp-screen-wait.md) · [4K 与 HTTPS 对比](docs/mcp-screen-wait-optimized.md) · [故障测试与 30 分钟稳定性测试](docs/mcp-screen-wait-optimized.md#failure-tests-for-23)
- **逐次测试数据（CSV）** · [模拟](docs/mcp-screen-wait.csv) · [实机](docs/mcp-screen-wait-live.csv) · [优化后模拟](docs/mcp-screen-wait-optimized-synthetic.csv) · [优化后实机](docs/mcp-screen-wait-optimized-live.csv) · [HTTPS](docs/mcp-screen-wait-transport.csv) · [对照](docs/mcp-screen-wait-checks.csv)
- **v1.3.2 数据（CSV）** · [对话框](docs/mcp-screen-wait-v132-live.csv) · [4K 稳定性](docs/mcp-screen-wait-v132-soak.csv) · [服务器内存](docs/mcp-screen-wait-v132-memory.csv)

## 错误修复

- **MCP 点击。** 使用归一化坐标时，必须指定绝对模式并同时提供 `x` 和 `y`。两个坐标均可为零。在指定位置右键单击时，现在只会按下右键。
- **鼠标抖动器与 MCP。** 成功发送键盘或鼠标输入后，空闲时间会重新计时。截图和被拒绝的请求不会重置计时。
- **Windows 设备识别。** 原有五个 EDID 使用相同的厂商和产品编号。Nomad 为各配置提供独立的显示器标识和型号，供 Windows 读取。摄像头也会报告自己的 USB 接口名称。Windows 也可能显示为该设备单独保存的名称。[Windows 如何选择显示名称](https://learn.microsoft.com/en-us/windows-hardware/drivers/install/devpkey-name--device-instance-)
- **Chrome 窗口缩放。** 打开、关闭 Chrome 侧边栏或拖动其边界时，远程画面会随可用宽度调整。此前查看器会把宽度变化误判为网页缩放。
- **多用户输入。** 切换 USB 指针布局时，USB 会短暂重连。其他已打开的控制台会同步新布局并恢复输入。
- **摄像头启动与码率恢复。** 启动时若 Go+ 未收到任何帧，控制台会报错。带宽恢复后，即使摄像头已达到帧率上限，码率仍可回升。
- **USB 配置恢复。** 切换摄像头后若主机无法完成 USB 配置，Go+ 会恢复基本 USB 配置。修改 USB 标识失败时会恢复已保存的设置。
- **菜单栏自动隐藏。** 用鼠标关闭设置且指针位于菜单栏外时，会恢复五秒自动隐藏倒计时。键盘焦点位于菜单栏内时，菜单栏保持可见。

## 详细说明

### 摄像头与麦克风

1. 通过 HTTPS 打开控制台。在 **Settings → Device** 中关闭 USB 显示模式，确认有两个空闲的 USB IN 端点，再启用 **Webcam**。先弹出并卸载已挂载的虚拟介质。更改此设备设置会使 USB 短暂重连。
2. 单击 **Webcam** 共享默认摄像头，或打开菜单选择其他摄像头。在浏览器中授予摄像头权限。同一时间只能由一个浏览器发送画面。需要传送语音时，单独开启 **Microphone**。
3. 在工作站的会议应用中选择 USB 摄像头。浏览器通过加密的 WebSocket 发送 JPEG 帧，Go+ 将其作为标准的 **1280 × 720 MJPEG USB 视频类（UVC）摄像头**输出，最高 30 fps。

校准从 **8 Mbps、25 fps** 开始，先预热一秒，再采集五个时长两秒的样本。传输期间，浏览器根据错过的上传时机、队列积压和上传延迟，在 **2–10 Mbps** 和 **15–30 fps** 范围内调整 JPEG 码率与帧率。校准和传输时，菜单显示实际接收码率、每秒确认接收的帧数和上传延迟。工作站尚未请求画面时，**Ready** 显示校准后的目标值。[摄像头传输控制与统计](docs/remote-webcam.md)

支持后台工作线程的浏览器可在线程中采集和编码视频帧。Safari 等 WebKit 浏览器也可以使用视频元素采集画面。停止共享或关闭控制台会释放本地摄像头，USB 视频输出恢复黑屏。Go+ 重启后保留 Webcam 设备设置。关闭该设置才会释放两个端点。

### 菜单栏与连接偏好

| 控件 | 单击图标 | 打开菜单 |
| --- | --- | --- |
| Screen | 切换只读预览。红色眼睛表示已暂停远程输入。 | 选择 EDID 或调整裁剪。 |
| Volume | 静音或恢复上次的非零音量。 | 调整播放音量。 |
| Webcam | 开始或停止摄像头共享。 | 选择摄像头或查看传输数据。 |
| Microphone | 开始或停止麦克风共享。 | — |
| Mouse Jiggler | 启动、暂停或继续移动。 | 设置计时器或查看剩余时间。 |
| Terminal | 在新标签页打开 Go+ 终端。 | — |

有菜单的控件支持鼠标悬停打开，触摸屏则可轻点箭头。**Settings → Appearance** 中的 **Show icon** 控制 Go+ 上的快捷图标是否可见。**Activate on Connect** 则由各浏览器单独保存，可为 Volume、Microphone、Webcam 和 Mouse Jiggler 分别设置。隐藏图标仍可自动启用功能。摄像头或麦克风正在共享而图标被隐藏时，可在对应设置行点击 **Stop sharing**。会话中临时切换开关不影响下次连接的偏好。

### 鼠标抖动器

新菜单栏默认隐藏此图标，可在 **Settings → Appearance** 中为 Mouse Jiggler 打开 **Show icon**。在 **Settings → Device → Mouse Jiggler** 中选择相对或绝对移动。

**要运行 30 分钟**，将鼠标悬停在鼠标抖动器图标上，点击「剩余」旁的时间，输入 `30m` 并按 **Enter**，然后点击图标启动。也可以点击输入框外部保存，或按 **Esc** 取消。

可按小时、分钟、秒的顺序使用 `h`、`m`、`s`，也可以按 `HH:mm:ss` 格式输入时长。仅输入数字时，单位为 **小时**，所以 `30` 表示 30 小时。

| 输入 | 运行时限 |
| --- | --- |
| `3h` 或 `3` | 3 小时 |
| `30m` 或 `00:30:00` | 30 分钟 |
| `55s` 或 `00:00:55` | 55 秒 |
| `1h30m` 或 `90m` | 1 小时 30 分钟 |
| `1h 30m 15s` 或 `01:30:15` | 1 小时 30 分 15 秒 |
| `0` 或 `00:00:00` | 不限时（∞） |

- **暂停和继续。** 点击图标暂停，在同一标签页中再次点击即可继续。例如，设定 30 分钟并运行 10 分钟后暂停，剩余时间为 `00:20:00`。保存新的时长会替换剩余时间。
- **关闭或暂停时。** 新开或刷新的标签页默认显示 **8 小时**（`08:00:00`）。只有执行暂停操作的标签页会记住剩余时间，刷新或关闭后即清除。
- **运行时。** 新连接的用户会看到实时倒计时。即使开启了 **Activate on Connect**，也不会重置正在运行的计时器。关闭浏览器后 Go+ 仍会继续计时，重启设备也会保留原截止时间。

启用后，如果连续 **60 秒** 没有键盘或鼠标输入，Go+ 会再随机等待 **0–30 秒**，然后轻微移动一次指针。无论是否有人查看桌面，移动间隔均为 **60–90 秒**。

Go+ 成功发送来自网页端或 MCP 的键盘或鼠标输入后，空闲时间会重新计时。截图、连接桌面或查询状态均不会重置空闲时间。运行截止时间保持不变。

### 画面裁剪与 EDID

**Screen → Cropping** 控制浏览器显示输入画面的哪个部分。**Auto** 自动检测黑边，**Manual** 可框选并保存区域或选择分辨率，**Off** 恢复完整画面。绝对指针输入会对齐可见内容。

**Screen → EDID** 和 **Settings → Screen → EDID** 控制工作站识别到的显示器。任选一个入口选择分辨率和刷新率，对应的 EDID 会提供厂商、产品编号和型号。

| 显示模式 | Go+ 报告的显示器型号 |
| --- | --- |
| 1920 × 1080，60 Hz | Dell U2414H |
| 2560 × 1440，60 Hz | Dell S2716DG |
| 3440 × 1440，60 Hz | Dell U3415W |
| 3840 × 2160，30 Hz | Dell P2415Q |
| 3840 × 2160，50 Hz | Acer XV273K |

要使用其他型号，请在 **Screen → EDID** 中上传相应的 EDID `.bin` 文件并选中。升级时会保留所选配置，原先单独设置的 **Monitor Name** 将由配置内的名称取代。

### 键盘与 MCP

在 **Keyboard → Keyboards** 中选择与工作站当前输入布局一致的选项，并关闭大写锁定。子菜单会标记当前布局，也可以从这里打开 **Show virtual keyboard**。Go+ 保存的目标布局同时用于 **Keyboard → Paste** 和 MCP 的 `type_text`。例如，选择 **French → Canadian Multilingual Standard** 后，两种输入方式都会按该布局发送重音字母所需的按键。

| 语言 | 目标布局 |
| --- | --- |
| 英语 | 美国（默认）、英国 |
| 法语 | 加拿大、法国、加拿大多语言标准 |
| 德语和西班牙语 | 德国、西班牙 |
| 中文 | 简体中文 · 微软拼音 |
| 俄语 | Windows 标准 ЙЦУКЕН |
| 波斯语 | 波斯语、波斯语标准版（ISIRI 9147） |

请按**目标设备的实体键盘布局**选择，包括手机和平板电脑。运行浏览器的电脑可以使用其他布局。Nomad 不会自动切换目标设备的布局。

- **加拿大法语**用 AltGr+2 输入 `@`，支持直撇号 `'`，无法直接输入弯撇号 `’`。
- **加拿大多语言标准**用 Shift+2 输入 `@`。如果右 Ctrl 用于选择扩展字符组，请使用此布局。右 Ctrl+Shift+B 可输入 `’`，因此 `C'est l’été.` 中的两种撇号都会保留。长破折号和表情符号仍需其他输入方式。

#### 增强兼容性

打开 **Keyboard → Keyboards**，即可在当前键盘布局下方找到**增强兼容性**（Additional Compatability）。更换布局或重启后，Go+ 仍会保留该设置。**Keyboard → Paste** 和 MCP 的 `type_text` 共用此设置。

Nomad 优先输入原字符。勾选此项（默认开启）后，仅当当前布局无法输入原字符且能够输入替代字符时，才会进行以下替换。

| 无法输入的字符 | 替换结果 |
| --- | --- |
| `‘` `’` `‚` | 英文直撇号 `'` |
| `“` `”` `„` | 英文直双引号 `"` |
| 短破折号 `–` 或长破折号 `—` | 连字符 `-` |
| 省略号 `…` | 三个英文句点 `...` |
| 不换行空格（U+00A0）或窄不换行空格（U+202F） | 普通空格 |

例如，使用**加拿大法语**布局粘贴 `C’est déjà l’été.` 时，Nomad 会输入 `C'est déjà l'été.`，并提示已替换两个字符。**加拿大多语言标准**布局则会保留两个弯撇号。控制台粘贴后会显示替换数量，MCP 通过 `replacedCount` 返回该数量。

**输入密码、命令等必须完全一致的内容时，请取消勾选。** 如果当前布局无法输入某个字符，Nomad 会在发送按键前拒绝整段文字。

#### 输入限制与 MCP 设置

两种输入方式每次最多接受 1,024 个字符，并会先检查整段文字。若仍有不支持的字符，系统会列出其 Unicode 码位，不发送任何按键。换行会发送 Enter，制表符会发送 Tab。使用微软拼音布局时，工作站须切换到中文输入模式并启用全拼及 V 模式，可输入由 Unicode 基本多文种平面内可打印字符组成的中英文混合文本。

Sipeed 提供了可选的 MCP 服务，用于截屏和发送输入。在 **Settings → AI → MCP Service** 启用后，使用生成的 API 密钥将客户端连接到 `https://<device>/api/mcp`。Nomad 的 `type_text` 使用已保存的布局。发送物理组合键可用 `press_keys`。记忆与 OCR 工具还需单独启用 **Memory Fabric**。[MCP 配置、工具与示例](docs/mcp-usage.md)

#### MCP 输入恢复

使用 MCP 服务器 v1.2.0 或更高版本时，请在调用 `type_text` 输入长文本前生成并保存新的 `operationId`。如果连接中断，重新连接后用该 ID 调用 `type_text_status`。如需停止，请调用 `cancel_type_text`，然后检查输入框。输入结束后，ID 保留十分钟。服务器重启会清空记录。[示例与恢复限制](docs/mcp-usage.md#typing-recovery)

在三次模拟测试中，每次重试输入 1,024 个字符，启用保护后，USB 键盘报告数均从 4,096 降至 2,048。在 Go+ 实机上断开连接，重新连接后分别在输入过程中和结束后重试，记事本中最终仍为 1,024 个字符。默认报告间隔保持为 30 毫秒。[测试结果与更短间隔的对比](docs/mcp-typing-recovery.md)

在[本地模型测试](docs/mcp-typing-recovery.md#client-guidance)中，要求客户端必须选择工具时，更新指引后，12 个恢复场景均选择了全屏截图，更新前为 0 个。允许模型直接用文字回答时，12 个场景中有 6 个请求了截图。建议客户端自行保存操作 ID，并在未收到响应时查询状态。

#### MCP 视觉反馈

在 `click_mouse`、`press_keys` 或 `type_text` 中加入 `"observe": {}`，即可获取整个内容区域的最新 JPEG 截图。省略该参数时，返回结果保持不变。此功能无需启用 Memory Fabric。

在 MCP v1.3.0 中，可用 `press_keys` 发送一次 Ctrl+O，等画面发生变化并稳定 200 毫秒后返回文件对话框的截图。

```json
{"keys":["ControlLeft","KeyO"],"observe":{"waitFor":"settled"}}
```

若只需等待首次变化，可用 `"waitFor":"change"`。如果无需发送输入，可调用 [`wait_for_screen`](docs/mcp-usage.md#wait_for_screen)。即使超时也要检查 `wait.status` 和返回的截图。不要为了获取截图而重复发送快捷键。[模拟测试结果](docs/mcp-screen-wait.md)

若只需检查某个输入框，可在 `observe` 中设置 `x`、`y`、`w` 和 `h`。以内容区域左上角为原点，单位为像素。绝对定位点击仍使用归一化坐标。单次截图默认在输入结束后等待 150 毫秒，JPEG 质量为 85，截图总超时时间为 2,000 毫秒，包含等待时间。

使用 `click_mouse` 的 `mode=capture`，传入同一 MCP 会话中最近 120 秒内返回的 `captureId` 以及原始 JPEG 中从零开始的 `pixelX` 和 `pixelY`。截图和操作反馈采用相同的裁剪规则。设置 `observe.detectChange` 可以比较输入前后的指定区域。画面变化并不代表操作已完成。

**分别检查输入和截图结果。** 输入成功表示 Nomad 已发送输入。如果 `structuredContent.observation.ok` 为 `false`，或截图中界面仍在切换，请先用 `screenshot` 查看当前画面，再决定是否重复操作。[局部截图示例、时间设置与截图元数据](docs/mcp-usage.md#visual-feedback-after-input)

##### 4K 下的 MCP 性能

如果已知要查看的区域，可以在发送操作时同时请求局部截图。在 Go+ 测试中，这样做将验证所需的调用次数从**两次减至一次**，比单独请求相同区域的截图**节省了 35% 的时间**。在全部 12 轮测试中，合并调用都更快。

| 客户端验证方式 | MCP 调用次数 | 耗时中位数 | JPEG 大小中位数 |
| --- | ---: | ---: | ---: |
| 操作后单独请求全屏截图 | 2 | 912 毫秒 | 567,802 字节 |
| 操作后单独请求局部截图 | 2 | 802 毫秒 | 3,540 字节 |
| 在操作中使用 `observe` 获取局部截图 | 1 | 519 毫秒 | 3,540 字节 |

与操作后单独请求全屏截图相比，合并调用**节省了 43% 的时间**。截取 480 × 70 的区域使图像数据量**减少了 99.4%**。截取区域越大，节省的数据量通常越少。

测试使用 MCP 服务器 v1.1.0，屏幕分辨率为 3840 × 2160，启用 Memory Fabric，JPEG 质量为 85，等待时间为 150 毫秒。三种方式轮换顺序，各测试 12 次。`type_text` 使用空字符串，以便在不发送按键的情况下测量截图和通信耗时。结果不含模型处理时间。

[v1.1.0 的客户端指引](docs/mcp-usage.md#tool-discovery-and-client-refresh)可以帮助客户端发现已有的功能。三个输入工具的说明现在都提到了 `observe`，服务器还提供了五个示例。上表比较了同一版本下不同方式的耗时，未衡量 AI 选择各方式的频率。

### USB 设备与指针模式

**Settings → Device** 显示已用和空闲的 USB IN 端点数。默认情况下，键盘和鼠标各占用一个端点，剩余五个。摄像头需要两个，虚拟音频需要一个，虚拟网络接口需要两个，因此三者可以同时使用。关闭 **Mouse → Mouse mode → Use one USB pointer endpoint** 会增加一个指针端点。

单端点模式只向工作站提供当前所选的指针设备。更改布局会影响所有查看者。鼠标抖动器会使用可用的鼠标；仅启用触控笔或触摸屏时，抖动器不可用。[USB 指针模式](docs/kvmgo-device-usb-hid.md)

在 **Settings → Device → Advanced** 中，复合 USB 设备和音频功能默认使用 **Logitech P710e**，存储设备使用 Logitech 驱动器名称，**USB Webcam Name** 默认为 **Anker Powerconf C200**。已保存的自定义值优先。下次启用 Webcam 或重启 Go+ 时，新的摄像头名称生效。**USB Configuration Name** 为可选项。

### 安装 Nomad

1. 查看发布说明中的 Go+ 固件要求，下载匹配的离线更新包。保留压缩的 `.tar.gz` 文件。[最新 Nomad 版本](https://github.com/maxhabra/NanoKVM-go-Nomad/releases/latest)
2. 在 **Settings → Check for Updates → Offline update** 中上传更新包。若使用未签名的包，请暂时关闭 **Update signature verification**。
3. 重启 Go+，重新开启此前关闭的签名验证，并在更新页面确认 Nomad 构建版本。

安装程序会检查设备型号、固件与启动分区布局。需要更换内核时，会先备份原镜像。[构建与打包指南](docs/build-packaging.md#nomad-go-offline-bundle) · [Sipeed 用户指南](https://wiki.sipeed.com/hardware/zh/kvm/NanoKVM_Go/user_guide.html) · [许可证](LICENSE)
