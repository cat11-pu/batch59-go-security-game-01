# batch59-go-safety-sys-03

模块路径：`gsb/batch59-go-safety-sys-03`
包名：`task`
实现文件：`mount_propagation_warden.go`
用例目录：`tests/`

## 题面

同一台机器上，两个共享挂载本应同步收到挂载事件，实际只有发起方变化，另一端仍停留在旧视图；更严重的是，本应隔离的私有挂载和不可绑定挂载也收到了来自 peer 组的事件，清理脚本在下层目录反复创建同一挂载。还有一个现象：一次事件影响的节点数超过运维设定的上限时，部分节点已经变更而其余节点没有，回滚只能靠人工比对。范围是 `gsb/batch59-go-safety-sys-03` 的 `mount_propagation_warden.go`，包名 `task`，核心类型 `MountPropagationWarden`，负责维护挂载树、传播模式、peer 组以及单次事件的有界投递。公开接口：
NewMountPropagationWarden(cfg PropagationConfig) *MountPropagationWarden
Config() PropagationConfig
AddMount(spec MountSpec) error
SetPropagation(id, mode, peerGroup string) error
JoinPeerGroup(id, peerID string) error
Trigger(id string) ([]PropagationDelivery, error)
RemoveMount(id string) error
Lookup(id string) (MountRecord, bool)
Mounts() []MountRecord
Snapshot() ([]byte, error)
Restore(data []byte) error
Stats() PropagationStats

需要落地的行为：
1. AddMount 要求编号非空且唯一，模式只能是 private、shared、slave、unbindable；父挂载必须已存在，空父编号只允许建立唯一根；深度超过 MaxDepth 返回 ErrMountDepth，数量达到 MaxMounts 返回 ErrMountLimit。
2. shared 必须带非空 peer 组；private 与 unbindable 不得带 peer 组；slave 可以带 peer 组以跟随该组事件。字段或模式不合法返回 ErrInvalidMount 或 ErrInvalidMode，失败不得留下半条记录。
3. Trigger 先把发起挂载计入投递；shared 向同组的所有成员横向扩散，再进入每个成员的子挂载；slave 只向下进入子挂载，不向同组回传；private 只到自身；unbindable 既不被传播到达，也不向子挂载继续。
4. 投递结果按挂载编号升序排列并去重，每个挂载最多出现一次；每条记录包含深度与到达方式，便于定位。
5. 一次事件的影响集合超过 MaxDeliveries 时返回 ErrPropagationBudget，整次事件不产生任何投递，事件计数与投递计数都不增加。
6. JoinPeerGroup 只接受两个 shared 挂载，把后者的整个 peer 组合并到前者；同组调用视为成功且不改变状态；任一方不是 shared 返回 ErrNotShared，未知挂载返回 ErrMountNotFound。
7. SetPropagation 可在模式之间切换；切到 shared 时按给定组加入，切离 shared 时清空 peer 组；相同参数重复设置保持幂等；未知挂载与非法参数分别返回 ErrMountNotFound 与 ErrInvalidMode。
8. RemoveMount 只允许移除叶子；仍有子挂载返回 ErrHasChildren；成功后从树与 peer 组中消失，未知编号返回 ErrMountNotFound。
9. Lookup 与 Mounts 返回副本并按编号升序；调用方修改返回值不得影响内部状态；Stats 汇总各模式数量、事件数与投递数。
10. 并发 Trigger 必须串行完成；每次调用要么拿到完整且稳定的投递集合，要么返回预算错误；事件序号严格递增且不跳号，供后续审计核对。
11. 快照覆盖挂载树、模式、peer 组、深度、事件序号与统计；恢复是整体替换，损坏载荷返回 ErrBadSnapshot 且原状态不变。
12. 配置在构造时复制，Config 返回副本；所有上限都按构造时的值执行，运行中不读取外部配置。

硬约束：peer 组合并与模式切换必须原子完成；单次事件投递受上限约束且失败不产生部分结果；事件按编号稳定排序并保证并发下顺序确定；快照恢复后状态一致。请交回三组证据：共享组一次事件的投递集合、预算不足时的事件与投递计数、快照恢复前后的挂载集合；并说明并发触发后的事件总数。

## 运行方式

```bash
go test ./...
```
