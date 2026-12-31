package types

// -------------------------------------------------------------------------
// TS 适配层: src/types/index.ts  coreTypes
// -------------------------------------------------------------------------
// Go 包成员只有包级命名空间。根包直接转出类型，CoreTypes 提供该 TS 命名空间的运行时函数。
type coreTypesNamespace struct{}

var CoreTypes coreTypesNamespace

func (coreTypesNamespace) FilterEscalatingDefaultMode(resolved ResolvedSettings) (Settings, error) {
	return FilterEscalatingDefaultMode(resolved)
}

func (coreTypesNamespace) IsBashToolBackgroundLaunchResult(value any) (bool, error) {
	return IsBashToolBackgroundLaunchResult(value)
}
