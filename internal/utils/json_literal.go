package utils

import (
	"encoding/json"
	"fmt"
)

// -------------------------------------------------------------------------
// TS 适配层: src/protocol/permissions.ts  PermissionUpdate
// -------------------------------------------------------------------------
// Literal 用分支标记的零值编码固定字符串或布尔值，调用方无需重复填写判别字段。
// 标记的 JSONLiteral 返回该常量的 JSON 表示。
type Literal[T interface{ JSONLiteral() string }] struct{}

func (Literal[T]) MarshalJSON() ([]byte, error) {
	var tag T
	return []byte(tag.JSONLiteral()), nil
}

func (*Literal[T]) UnmarshalJSON(data []byte) error {
	var tag T
	want := tag.JSONLiteral()
	var got, expected any
	if err := json.Unmarshal(data, &got); err != nil {
		return err
	}
	if err := json.Unmarshal([]byte(want), &expected); err != nil {
		return err
	}
	if got != expected {
		return fmt.Errorf("expected JSON literal %s, got %s", want, data)
	}
	return nil
}
