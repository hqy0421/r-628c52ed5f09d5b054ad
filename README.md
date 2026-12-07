# RelayClock

RelayClock 是游泳接力试采的 HTTP 复盘服务。导入参考计时钟的发令读数、触板计数和摄像机帧号，校对每条设备时基，再检查各泳道棒次的触壁用时与触壁至下一棒离台的间隔。样本完全合成，服务不接实物设备。

## 从空目录开始

需要 Go 1.23 或后续兼容版本，无第三方依赖。请由一个服务实例独占一个数据目录。

```bash
go run ./cmd/relayclock -listen 127.0.0.1:8080 -data ./trials
```

在另一终端执行下面的操作。首次用新的数据目录导入，重复提交同一试采 ID 会返回 409。

```bash
base=http://127.0.0.1:8080
curl -fsS -H 'Content-Type: application/json' --data-binary @examples/dock.json "$base/trials"
curl -fsS "$base/trials/dock-practice/replay"
curl -fsS -X PUT -H 'Content-Type: application/json' --data-binary @examples/camera-shift.json "$base/trials/dock-practice/marks"
curl -fsS -H 'Content-Type: application/json' --data-binary @examples/late-frame.json "$base/trials/dock-practice/signals"
curl -fsS "$base/trials/dock-practice/splits.csv"
```

首次回放里 L4 的第 1 次交接为 38 至 122 ms。L5 第 1 次触壁有两条候选，离台暂缺，备用摄像机的原始帧仍可查看。改标后 L4 交接为 78 至 162 ms。补帧后 L5 的第 1 次触壁仍有歧义，第 2 棒游程已可计为 30598 至 30682 ms。最终 CSV 可与 `examples/dock-r3.csv` 对照。

## 录像括号与触板补录

同一次练习常要反复补录触板：缺板的那一棒，录像只能给出「最后一帧还没有触壁」和「下一帧已经接触」两张边界帧。RelayClock 把这两张帧配成**触壁括号**，直接接入上面的泳道分段，不另设平行流程。

```bash
base=http://127.0.0.1:8080
curl -fsS -H 'Content-Type: application/json' --data-binary @examples/bracket-practice.json "$base/trials"
curl -fsS "$base/trials/bracket-practice/replay"
curl -fsS "$base/trials/bracket-practice/splits.csv"
curl -fsS -X POST -H 'Content-Type: application/json' --data-binary @examples/pad-backfill.json "$base/trials/bracket-practice/signals"
curl -fsS "$base/trials/bracket-practice/splits.csv"
```

`examples/bracket-practice.json` 是两条泳道、各两棒的合成练习：第 1 棒没有触板，只有同一摄像机的前后两帧（L1 投影为 29950–29975 ms，L2 为 30000–30025 ms），第 2 棒有板。首次生成的分段 CSV 与 `examples/bracket-r1.csv` 逐字节一致：两条第 1 棒游程的终点状态是 `inferred`，区间取两张帧投影区间的保守外包络；交接间隔仍按「推断触壁减离台」计算（L1 为 175–200 ms）。回放里每个推断选点都带 `brackets`，其中 `before_signal` 与 `after_signal` 始终保留两条录像依据的信号 ID。

`examples/pad-backfill.json` 带 `revision: 1`，走既有追加信号的乐观锁流程补入两块第 1 棒触板；原样重发同一批会因版本过期得到 409。补录后的 CSV 与 `examples/bracket-r2.csv` 一致，一份数据里同时出现两种结局：

- L1 补板 29960 ms 落在括号 [29950, 29975] 内：补来的真实触板成为权威触壁证据，游程与交接改按板读数（L1 第 1 次交接为 190 ms 点值，端点状态回到 `observed`），两条录像帧仍挂在该选点的 `brackets` 上作为佐证。
- L2 补板 30400 ms 与括号 [30000, 30025] 不相交：两类证据不相容，L2 第 1 棒的交接行标为 `evidence_conflict`（−200 ms）。回放中该交接的触壁选点携带结构化 `conflict`（冲突类型 `touch_evidence`、泳道棒次、补板信号与时间、整段括号），评审结果的 `conflicts` 汇总全部冲突；泳道报表在 `touch_ambiguous` 之后追加 `touch_inferred`、`touch_conflict`、`exchange_conflicts` 三列计数。

## 操作和时间合同

| 方法与地址 | 功能 |
| --- | --- |
| POST /trials | 写入完整试采，服务分配版本 1 |
| GET /trials/{id} | 查看当前试采的来源、原始信号、窗口和标记 |
| PUT /trials/{id}/marks | 以 `revision` 和完整 `marks` 数组替换标记。空数组清空标记 |
| POST /trials/{id}/signals | 以 `revision` 和非空 `signals` 数组追加未见过的信号 ID |
| GET /trials/{id}/replay | 查看投影、标记身份、触壁与离台候选、录像括号、证据冲突及棒次测量 |
| GET /trials/{id}/splits.csv | 下载当前快照的分段时间、端点状态与信号身份 |

一次修改使用当前版本，成功后递增。错误字段、无效引用、重复信号或无效标记返回 400，整次修改无效。找不到试采返回 404，试采 ID 已存在或版本已过期返回 409。JSON 回放和 CSV 各自使用单次读取的快照，可用返回的版本核对是否对应。重启后读取当前快照。

参考钟以毫秒表示，触板读数是设备计数，录像读数是帧号。设备的 `raw_radius` 以对应原生坐标计。触板与录像各用两个标记作有界线性校准。标记中的参考区间包含两端，先按原生区间传播误差，然后向外取整到毫秒。标记不足或原生误差区间越出标记，保留原始观测及原因。在零点附近，参考钟发令的不确定区间可伸到零点以前。

每条泳道用预登记的互不重叠窗口指定预期到壁时段，含起点、排除终点。投影区间碰到窗口即可成为候选，只有唯一且完全落入窗口时才选定。第一棒游程从发令开始，后续棒从本泳道上一次离台开始，游程终点为该棒触壁。末棒没有后续离台要求。交接间隔为离台减触壁，允许负值。缺失或歧义时不给出点估计。端点可观测但顺序不确定时，游程只给出与非负时长相容的范围及状态。原始数据与不确定性均独立于比赛成绩判定。

录像括号的输入编码有三种等价写法：信号 `kind` 直接用 `touch_before`（最后一帧无触壁）与 `touch_after`（下一帧已接触），来源为 `video` 且带 `lane`；或用 `kind:"touch"` / `kind:"video_touch"` 并在 `phase`（或 `touch_phase`）字段标注帧角色，角色值接受 `before`/`pre`/`last_frame`/`no_contact`/`0` 与 `after`/`post`/`next_frame`/`contact`/`1` 等常见别名；不带角色的视频 `touch` 帧按原生帧号顺序两两配对，低帧号为前边界、高帧号为后边界。相位标签只允许出现在这类录像帧上，来源、事件种类、帧角色或泳道不一致会使整批写入返回 400。

括号在同一泳道、同一预登记棒次窗口内按摄像机来源分组、按原生帧号配对：两张帧都必须成功投影（通过两标记有界校准且未越出标记范围）并与窗口相交，才产出推断范围，取值为前帧投影区间下界与后帧投影区间上界的保守外包络；点投影时就是两帧之间的精确跨度。只有一张有效帧、帧无法校准或不属于该泳道该棒时不产生范围，该终点沿用既有的缺失/歧义判定，不会借用其他棒次或其他泳道的帧。推断选点状态为 `inferred`，并在 `brackets` 中保留每个括号的前后帧信号 ID。后续补录的真实触板与任一括号区间相交（闭区间、含端点）时，板读数成为 `observed` 权威证据，括号保留为两条录像依据；与所有括号都不相交时，触板仍作为数值端点，但对应交接测量置 `evidence_conflict`，冲突细节进入回放选点的 `conflict`、评审结果的 `conflicts` 与泳道 CSV 的 `touch_conflict`、`exchange_conflicts` 计数。

## 场边浏览器工作台

启动服务后访问 http://127.0.0.1:8080/workshop/。可以导入 `examples/dock.json`，也可以用试采 ID 打开已有试采（例如 `bracket-practice`）。总览使用原生回放结果标记计划窗口、时刻范围和分段，并保留对原信号的直接入口：推断触壁单元格显示 `Video bracket inferred` 及两条虚线帧按钮，分段表同时列出括号的前后帧身份；时间线在触壁行画出蓝色括号条带表示推断范围，帧标记按前/后边界着色。补板与括号不相容时，条带和状态徽标变红，总览在时间线下方显示红色冲突面板，逐条给出泳道棒次、冲突说明以及补板和两条录像帧的跳转入口。校准页显示设备原坐标、标记参考范围和覆盖统计。观测页可按泳道、设备、映射状态和信号 ID 筛选，事件列区分 `touch_before`/`touch_after`，详情中给出帧角色说明，表只导出匹配的记录。

校准、泳道和读数 CSV 都附有试采修订号，从工作台下载时如果试采刚被更新，服务会要求先刷新。原来的分段 CSV 入口照常使用。每条现场检查记录连同当时的试采修订保存，处理后可另记结论，且不会修改原始观测或自动配对。试采或检查记录被别人修改后，过期的检查表单不能覆盖现有记录。

`go test ./...` 包括工作台读写、版本判定和导出检查。浏览器走查使用系统上的 Chromium 或 Edge。设置环境变量 `CHROMIUM_BIN` 为浏览器可执行文件后，在仓库根目录运行 `node checks/browser.mjs`。


## 公开检查

```bash
go test ./...
go build ./cmd/relayclock
bash scripts/verify.sh
```

最后一条使用临时数据目录和本地回环 HTTP，检查校准修改、过期修改被拒、补帧、CSV 与重开。需 Bash、curl 和 diff。可用 `RELAYCLOCK_VERIFY_PORT` 设置空闲端口。同一脚本还导入 `examples/bracket-practice.json`，把首版分段 CSV 与 `examples/bracket-r1.csv` 逐字节对照并检查推断括号字段，再追加 `examples/pad-backfill.json`、核对 `examples/bracket-r2.csv`（含 L2 第 1 棒的 `evidence_conflict` 交接行）以及重复补录返回 409。
