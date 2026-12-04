# batch59-go-game-render-10

模块路径：`gsb/batch59-go-game-render-10`
包名：`task`
实现文件：`texture_residency_planner.go`
用例目录：`tests/`

## 题面

同一帧里，角色近景贴图已经请求到最精细的一层，远处地形却还占着高分辨率层不放；上传额度被远处的旧层吃满，近景连续几帧停在模糊层，驻留字节还越跑越高。根因是驻留层、本帧上传额度和回收顺序各算各的，没人把请求合并、优先级和总字节放进同一个结算。范围是 gsb/batch59-go-game-render-10 的 texture_residency_planner.go，包名 task，核心类型 TextureResidencyPlanner，负责登记纹理细节层清单、按帧合并请求、在字节与上传条数双重预算内提升驻留层，并在总字节超限时按确定顺序回收。

公开接口：NewTextureResidencyPlanner(cfg ResidencyConfig) (*TextureResidencyPlanner, error)；Config() ResidencyConfig；Register(d TextureDesc) error；Registered() []string；BeginFrame(frame int) error；Request(req StreamRequest) error；Resolve() (FramePlan, error)；ResidentMip(id string) (int, bool)；ResidentBytes() int；Frame() int；Snapshot() ([]byte, error)；Restore(data []byte) error。

故障与边界：
1. 纹理标识为空、细节层清单为空、任一层字节非正、起始层越界或优先级为负时返回 ErrInvalidTexture，登记失败不改变已有纹理与驻留字节。
2. 同一标识重复登记返回 ErrDuplicateTexture；登记后的初始驻留字节合计超过 MaxResidentBytes 时返回 ErrResidentBudget，整条登记回滚。
3. 上限字段必须为正、迟滞帧数不得为负，否则构造返回 ErrInvalidConfig；Registered 按标识升序返回，不依赖内部遍历顺序。
4. BeginFrame 的帧号不得小于当前帧，小于返回 ErrFrameOrder；同一帧重复调用不重置已收集的请求。
5. Request 只接受已登记纹理与合法细节层，否则返回 ErrUnknownTexture 或 ErrInvalidMip；同一帧同一纹理多次请求取最精细的一层，只保留一条意向。
6. 目标层比当前层精细时，从当前层的上一档逐层提升到目标层，每个细节层算一条上传，上传字节数为各层字节之和；上传记录以当前驻留层为起点、目标层为终点，提升完成后驻留字节按目标层那一层的字节计，单条纹理的提升必须整段完成，不允许只上传一半。
7. 本帧上传按优先级从高到低、同优先级按标识升序选择；超过 MaxUploadsPerFrame 或 MaxUploadBytesPerFrame 的请求延后到下一帧，不报错也不丢请求。
8. 目标层比当前层粗时，只有连续 HysteresisFrames 帧都请求更粗层才真正下降，下降时直接落到目标层；期间任何同层或更精细请求都把计数清零。
9. 提升后的驻留字节可能超过 MaxResidentBytes 时，先按优先级从低到高、同优先级按标识升序把其他纹理整体降回各自最粗层，释放量按当前层字节减最粗层字节计算，回收记录写明起止层与释放字节；仍不够则延后本次提升。
10. Resolve 返回的上传与回收记录分别按执行顺序排列，FramePlan 带结算后的驻留字节与延后请求；同一帧重复 Resolve 返回同一计划，不重复扣减。
11. ResidentMip 与 ResidentBytes 只反映已结算状态；未知纹理返回 false，不得用零值冒充已驻留。
12. 快照包含纹理清单、当前驻留层、迟滞计数、帧号与延后请求；恢复后驻留字节与上传资格一致，损坏字节返回 ErrBadSnapshot 且原状态可用；并发登记、请求与结算必须串行化。

硬约束：每帧的上传条数与上传字节都有硬上限，超出只能延后不能拆分；总驻留字节超过上限时必须按确定次序回收；帧号、请求合并与计划排序必须确定；快照与恢复要保留迟滞进度和延后请求。

验收：交回一帧内的上传条目、被回收纹理与释放字节、延后到下一帧的请求，以及恢复快照后的驻留层结果；本地自测全部通过，不得改测试或按固定输入写死，只做本地实现，所有接口只依赖标准库。

## 运行方式

```bash
go test ./...
```
