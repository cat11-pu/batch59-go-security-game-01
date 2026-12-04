# batch59-go-safety-other-02

模块路径：`gsb/batch59-go-safety-other-02`
包名：`task`
实现文件：`media_sanitization_controller.go`
用例目录：`tests/`

## 题面

介质退役策略执行后，一块准备退役的固态盘当天就被放行，抽样读回只覆盖了很小的范围，盘上仍能恢复出旧数据；另一块磁带按擦除计划处理后送去做数据恢复，介质类型根本没有参与方法是否足够的判断。销毁记录在系统里还能被重新登记，审计链也无法证明哪一步被改动。范围是 gsb/batch59-go-safety-other-02 的 media_sanitization_controller.go，核心类型为 MediaSanitizationController，负责介质登记、净化方法适配、执行与验证、退役放行以及防篡改审计链。构造用 NewMediaSanitizationController(cfg SanitizeConfig)，主要接口包括 RegisterDevice(spec DeviceSpec) (DeviceState, error)、PlanSanitization(tag string, method string) (DeviceState, error)、ApplySanitization(tag, operator string) (DeviceState, error)、RecordVerification(tag string, sample SampleResult) (DeviceState, error)、FailSanitization(tag, reason string) (DeviceState, error)、ReleaseDevice(tag, destination string) (DeviceState, error)、Device(tag string) (DeviceState, bool)、DeviceCount() int、Events() []AuditEvent、VerifyAudit() (int, error)、Snapshot() ([]byte, error) 与 Restore(data []byte) error。

1. 资产标识不能为空或全空白，同一标识只能有一条记录；登记数达到 MaxDevices 返回 ErrAssetLimit。介质只接受 hdd、ssd、tape，数据分级只接受 public、internal、secret，大小必须为正整数，否则分别返回 ErrInvalidMedia、ErrInvalidClass、ErrInvalidSize。
2. 状态只允许 registered、planned、sanitized、verified、released、destroyed、failed 七种；登记后为 registered，已经 released 或 destroyed 的记录从活动表移除并留下墓碑。
3. 净化方法只接受 clear、purge、destroy。public 介质三种方法都可用；internal 只允许 purge 与 destroy；secret 只允许 destroy，方法不足返回 ErrMethodInsufficient，未知方法返回 ErrInvalidMethod。
4. 磁带介质一律只能销毁，任何擦除或清除计划都按方法不足拒绝，不能因为数据分级是 public 就放行。
5. 只有 registered 与 failed 可以进入 planned；failed 重新计划时方法强度不得低于上一次，clear 小于 purge 小于 destroy，降低强度返回 ErrMethodDowngrade。计划成功记录方法与目标状态。
6. 执行只接受 planned，操作者不能为空，否则返回 ErrInvalidOperator；执行成功进入 sanitized 并记录操作者，同一设备重复执行返回 ErrInvalidState。
7. 验证只接受 sanitized；每次调用消耗一次尝试，尝试数达到 MaxVerifyAttempts 后返回 ErrSampleBudget。clear 与 purge 的读回块数必须在一到 MaxSampleBlocks 之间，越界返回 ErrSampleBudget；读回发现残留时设备转 failed 并返回 ErrResidualData。
8. destroy 不要求读回块数，但必须提供非空见证人，否则返回 ErrInvalidWitness；见证通过后进入 verified。验证期间设备被跟踪的尝试次数与读回块数写入状态，失败后不会自动清零。
9. 失败只接受 planned 与 sanitized，原因不能为空；失败进入 failed，保留原方法与已经消耗的尝试数，之后可以按强度不降低的方法重新计划。
10. 放行只接受 verified，去向不能为空；clear 与 purge 进入 released，destroy 进入 destroyed，两者都从活动表移除并写入永久墓碑，销毁后的资产标识不能再次登记。每次状态迁移追加一条审计事件，序号连续、前序摘要衔接，事件数达到 MaxAuditEvents 后拒绝迁移。
11. 快照保存活动设备、墓碑、尝试数与完整审计链；恢复时校验状态、方法、墓碑与摘要链，恢复后处于 sanitized 的设备仍是待验证，不得被当作 verified。坏快照返回 ErrBadSnapshot 且原状态不变。全部迁移、计数与审计追加在同一把锁内完成，并发执行同一设备只能有一个成功。

验收：本地构建、静态检查与测试全部通过，不得修改测试、跳过或按固定输入写死，也不得接触真实磁盘、真实销毁设备或外部服务。交回各分级的可用方法矩阵、抽样与尝试预算的核算结果，以及快照恢复后的审计链长度与设备状态。

## 运行方式

```bash
go test ./...
```
