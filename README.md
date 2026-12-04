# batch59-go-game-dev-10

模块路径：`gsb/batch59-go-game-dev-10`
包名：`task`
实现文件：`match_cascade_resolver.go`
用例目录：`tests/`

## 题面

一次看起来普通的三连交换在结算后把两块本不该相邻的棋子拼到了一起：交换先触发竖向消除，下落补位又凑出横向消除，但得分只按第一次消除算，补位顺序在不同场次也不一致，赛后回放与服务器盘面完全对不上。范围是 gsb/batch59-go-game-dev-10 的 match_cascade_resolver.go，包名 task，核心类型 MatchCascadeResolver，负责校验盘面与交换、同时识别横向和竖向连消、按列做稳定下落、从给定补充序列补位，并把一次交换引发的全部连锁当作一个整体结算。

公开接口：NewMatchCascadeResolver(cfg ResolverConfig, board [][]string, refill []string) (*MatchCascadeResolver, error)；Config() ResolverConfig；Board() [][]string；RefillsRemaining() int；ResolveSwap(req SwapRequest) (MoveResult, error)；PossibleMoves() []SwapRequest；Score() int；Moves() int；Round() int；AdvanceRound() int；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 盘面各行长度必须一致且非空，棋子只能是约定色块，初始盘面自带三连时返回 ErrInvalidBoard；配置中的连锁上限、步数上限、基础得分与连锁递增额必须为正，否则返回 ErrInvalidConfig。
2. 交换坐标越界、两格不相邻、任一方为空、请求标识为空时返回 ErrInvalidSwap，盘面、得分与步数都不改变。
3. 交换成功时结果码为 ok；交换后两格都不参与任何三连时原样换回，结果码为 no_match，不消耗步数额度；同一请求标识再次提交直接返回首次结果。
4. 连消同时识别横向与竖向长度不小于三的同色连续段，两段相交时交叉格只清除并计分一次。
5. 每个消除格在第一步按基础得分计分，连锁每推进一层按递增额提高单格得分，总得分是各步之和。
6. 清除后每列保留的棋子按原相对次序下落，空位留在列顶；补位按行从上到下、同行走列号从小到大，从补充序列头部逐格取用。
7. 补充序列在中途耗尽而仍有空位时返回 ErrRefillExhausted，整次交换连同已产生的得分、步数与盘面一起回滚。
8. 连锁步数达到上限后仍有新的三连时返回 ErrCascadeBudget，同样整体回滚，不允许只保留前几步的中间盘面。
9. 产生至少一步连消的交换消耗一次步数额度，no_match 与各类错误不消耗；额度用尽返回 ErrMoveBudget，AdvanceRound 清零步数、递增轮次并返回新轮次，盘面、得分和补充序列保持不变。
10. PossibleMoves 返回所有能让某一方形成三连的相邻交换，按起始行、起始列、目标行、目标列升序排列，只读不改变任何状态。
11. 请求标识在成功、回滚和 no_match 三种情况下都要留下首次结论；同一标识并发提交只有一个执行，其余等待并复用同一结果。
12. 快照包含盘面、补充序列与已取位置、得分、步数、轮次和请求结论；恢复后盘面与序列完全一致，损坏字节返回 ErrBadSnapshot 且原状态可用。

硬约束：一次交换引发的消除、计分、下落、补位与连锁必须原子提交，任何失败都回到交换前；请求标识必须幂等，连锁步序与补位顺序必须确定；连锁层数、单轮步数与补充序列长度都受硬上限约束；快照与恢复要保留序列消费位置和请求结论。

验收：交回一次交换产生的逐步消除格、每步得分、补位后的盘面，以及补充序列耗尽时的回滚结果；本地自测全部通过，不得改测试或按固定输入写死，只做本地实现，所有接口只依赖标准库。

## 运行方式

```bash
go test ./...
```
