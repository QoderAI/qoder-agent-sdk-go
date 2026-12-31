package types

// FeedbackResult 描述 CLI 反馈提交结果。
type FeedbackResult struct {
	Success   bool    `json:"success"`
	Message   string  `json:"message"`
	RequestID *string `json:"requestId,omitempty"` // RequestID 是服务端在成功提交后返回的请求 ID。
}
