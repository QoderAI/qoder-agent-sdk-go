package utils

import (
	"encoding/json"
	"fmt"
	"slices"
)

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/common.ts  SDKStatus, AccountInfo.apiProvider
// -------------------------------------------------------------------------
// StringEnum 保留字符串字段的 Go 表示，并在 JSON 边界校验 TS 限定的取值。
type StringEnum[T interface{ StringEnumValues() []string }] string

func (value StringEnum[T]) MarshalJSON() ([]byte, error) {
	if err := value.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(string(value))
}

func (value *StringEnum[T]) UnmarshalJSON(data []byte) error {
	var text *string
	if err := json.Unmarshal(data, &text); err != nil {
		return err
	}
	if text == nil {
		return fmt.Errorf("expected a string enum, got null")
	}
	decoded := StringEnum[T](*text)
	if err := decoded.validate(); err != nil {
		return err
	}
	*value = decoded
	return nil
}

func (value StringEnum[T]) validate() error {
	var enum T
	allowed := enum.StringEnumValues()
	if !slices.Contains(allowed, string(value)) {
		return fmt.Errorf("invalid string value %q, expected one of %q", value, allowed)
	}
	return nil
}
