# batch59-go-game-dev-15

模块路径：`gsb/batch59-go-game-dev-15`
包名：`task`
实现文件：`bracket_progression_ledger.go`
用例目录：`tests/`

## 题面

三人签表创建后，轮空位被当成一场必须上报的比赛，后续轮次一直停在待定；另一个赛区里，系列赛只打了一局就被判定结束；两个管理入口同时上报同一场，胜者被推进了两次。根因是签位、轮空与场次结果没有形成固定且只落一次的推进链。

范围是 gsb/batch59-go-game-dev-15 的 bracket_progression_ledger.go，包名 task，核心类型 BracketProgressionLedger，负责签表创建、场次查询、结果上报、弃权裁定、下一场查询、排名、冠军与状态快照。签位和轮次完全由参赛者顺序决定，不使用随机源。

公开接口：
NewBracketProgressionLedger(cfg BracketConfig) *BracketProgressionLedger
Config() BracketConfig
CreateBracket(bracketID string, entrants []string) (BracketState, error)
Bracket(bracketID string) (BracketState, bool)
Match(bracketID, matchID string) (MatchState, bool)
Matches(bracketID string) []MatchState
ReportResult(bracketID, matchID, winner string, winsA, winsB int) (MatchResult, error)
Forfeit(bracketID, matchID, entrantID string) (MatchResult, error)
NextMatch(bracketID, entrantID string) (MatchState, bool)
Standings(bracketID string) []EntrantRecord
Champion(bracketID string) (string, bool)
BracketCount() int
Snapshot() ([]byte, error)
Restore(data []byte) error

行为与边界：
1. 参赛者上限小于二、签表上限非正或系列赛长度不是正奇数时返回 ErrInvalidConfig；签表标识为空、参赛者少于二、超过上限或有重复标识返回 ErrInvalidRequest。
2. 参赛者按入参顺序获得一基种子；签表位数取不小于人数的二次幂，多出的位置作为轮空。首轮第一种子对最后位置，第二种子对倒数第二位置，依此类推。
3. 轮空场在创建时即完成并自动晋级，胜场记零且不能被上报；没有轮空的首轮场次为就绪态，后续轮次在双方都产生前保持待定。
4. 场次编号由轮次与槽位组成，轮次从一起，槽位从一起；总场次数为签表位数减一。签表标识重复返回 ErrBracketExists，超过签表名额返回 ErrBracketQuota。
5. 上报要求场次就绪且未完成；未就绪返回 ErrMatchNotReady，已完成返回 ErrMatchClosed，胜者不是参赛者返回 ErrInvalidWinner。
6. 系列赛所需胜场为长度加一再除以二；胜者胜局必须恰好等于所需胜场，败者胜局小于所需胜场且非负，否则返回 ErrInvalidScore。
7. 上报成功后胜者按固定槽位进入下一轮，败者标记淘汰；下一轮两个槽位都填满时转为就绪，只有一方时保持待定。决赛完成时设置冠军。
8. 同一场次的结果只落一次；重复上报、并发上报和弃权竞争都只有一个先到者生效，其余返回 ErrMatchClosed，不得重复推进。
9. 弃权只允许就绪且未完成的场次，弃权者必须是参赛者，对手按所需胜场获胜并标记为弃权胜；弃权沿用正常晋级路线，不能让已淘汰者重新进入。
10. 下一场查询返回该参赛者按轮次与槽位排序的第一场未完成场次；已淘汰、已夺冠或不在签表中的参赛者返回未找到，轮空场不作为下一场。
11. 排名按胜场降序、负场升序、种子升序排列；冠军排在最前，决赛负者其次，轮空不计胜场但计入排名。冠军查询只在决赛完成后返回成功。
12. 快照覆盖签表、每场双方、比分、状态、轮空标记、淘汰与冠军；恢复是整体替换，恢复后已完成场次不能重报、轮次与槽位编号不回退，损坏或空载荷返回 ErrBadSnapshot 且现有签表不变。

硬约束：结果上报、弃权与晋级在同一步完成（并发/原子）；参赛者、签表与场次数量有上限（上限/预算）；结果一次落定且终态不可覆盖（幂等/顺序）；快照保留完整晋级链与冠军状态（快照/恢复）。

交付时给出三人签表轮空场的自动晋级结果、需两胜系列赛中一比零与二比一的裁定，以及同一场并发上报的胜负。

## 运行方式

```bash
go test ./...
```
