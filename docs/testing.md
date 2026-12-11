# kos-devicemanager 测试与覆盖率

本页承载从根 README 移出的测试范围、覆盖率口径与未验证项。

## 测试与覆盖率

- 单测住在 `pkg/devicemanager/*_test.go` 与 `cmd/kosdevicemanager/main_test.go`，覆盖
  `DEVICE-AC-1`～`DEVICE-AC-8` 的产品规则：节点摘要、四层事实、占用、缺层告警、
  事实/投影陈旧、无效事实与只读声明。用例按 `Test<场景>__<可观察预期结果>` 命名，
  `DEVICE-TC-*` / `KOSD-TC-*` 只作追溯注释。
- 集成用例住在 `tests/integration/`：`component-lifecycle` 验证组件启停与直读拒绝，
  `page-projection` 验证投影陈旧与事实/无效标记分离，`read-only` 验证页面写方法
  拒绝与四态渲染页无写入口。这些依赖宿主组合，不计入单测覆盖率。
- 覆盖口径：`make cover` 统计本仓自有生产源码 `pkg` 与 `cmd` 的 Go **语句**覆盖率，
  零命中文件计入分母，测试与集成源码排除，按取整前比例判定 ≥80%。Go 只提供语句
  口径，数值不等于物理行率。
- 平台契约：`KOSD-TC-155/157` 的装载、卸载与重装由 `kosd` 与 `kos-conformance`
  覆盖；本仓只保制品校验与可装载性（`package_test.go`）。
- 未验证：设备页窄窗进出、返回与无权不展示归外壳（kos-dashboard）的浏览器验收；
  本仓数据单测不代替该旅程。
