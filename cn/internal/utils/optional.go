package utils

// ClonePointer 复制可选值，保留缺省。用于将 TS 对象复制时按值保存的基本字段与 Go 输入隔离。
func ClonePointer[T any](value *T) *T {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}
