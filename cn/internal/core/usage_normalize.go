package core

import (
	"encoding/json"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/protocol"
)

func normalizeSessionCreditsUsage(value json.RawMessage) *protocol.SessionCreditsUsage {
	object := usageRecord(value)
	totalCredits := assignUsageField[float64](object, "total_credits")
	rawModelUsage := usageRecord(object["model_usage"])
	if totalCredits == nil || *totalCredits < 0 || rawModelUsage == nil {
		return nil
	}
	modelUsage := make(map[string]struct {
		Credits float64 `json:"credits"`
	}, len(rawModelUsage))
	for model, raw := range rawModelUsage {
		credits := assignUsageField[float64](usageRecord(raw), "credits")
		if credits != nil && *credits >= 0 {
			modelUsage[model] = struct {
				Credits float64 `json:"credits"`
			}{Credits: *credits}
		}
	}
	return &protocol.SessionCreditsUsage{TotalCredits: *totalCredits, ModelUsage: modelUsage}
}

func normalizeUsageInfo(value json.RawMessage) *protocol.UsageInfo {
	object := usageRecord(value)
	if object == nil {
		return nil
	}
	usage := &protocol.UsageInfo{
		UserID:               assignUsageField[string](object, "userId"),
		UserType:             assignUsageField[string](object, "userType"),
		TotalUsagePercentage: assignUsageField[float64](object, "totalUsagePercentage"),
		IsHighestTier:        assignUsageField[bool](object, "isHighestTier"),
		UpgradeURL:           assignUsageField[string](object, "upgradeUrl"),
		IsQuotaExceeded:      assignUsageField[bool](object, "isQuotaExceeded"),
		IsPlanQuotaProrated:  assignUsageField[bool](object, "isPlanQuotaProrated"),
	}
	usage.ExpiresAt = assignUsageField[float64](object, "expiresAt")
	usage.UserQuota = normalizeQuotaBucket(object["userQuota"])
	usage.AddOnQuota = normalizeAddOnQuota(object["addOnQuota"])
	usage.OrgResourcePackage = normalizeOrgResourcePackage(object["orgResourcePackage"])
	return usage
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/usage-normalize.ts  isRecord, isFiniteNumber, assignNumberField, assignStringField, assignBooleanField
// -------------------------------------------------------------------------
// 逐字段解码。RawMessage 保留缺省、null 及错型的区别；float64 解码拒绝非有限数字。
func usageRecord(raw json.RawMessage) map[string]json.RawMessage {
	var object map[string]json.RawMessage
	if json.Unmarshal(raw, &object) != nil {
		return nil
	}
	return object
}

func assignUsageField[T string | bool | float64](source map[string]json.RawMessage, key string) *T {
	var value *T
	if raw := source[key]; raw != nil && json.Unmarshal(raw, &value) != nil {
		return nil
	}
	return value
}

func normalizeQuotaBucket(value json.RawMessage) *protocol.UsageQuotaBucket {
	object := usageRecord(value)
	if object == nil {
		return nil
	}
	bucket := protocol.UsageQuotaBucket{
		Total:      assignUsageField[float64](object, "total"),
		Used:       assignUsageField[float64](object, "used"),
		Remaining:  assignUsageField[float64](object, "remaining"),
		Percentage: assignUsageField[float64](object, "percentage"),
		Unit:       assignUsageField[string](object, "unit"),
	}
	if bucket == (protocol.UsageQuotaBucket{}) {
		return nil
	}
	return &bucket
}

func normalizeAddOnQuota(value json.RawMessage) *protocol.UsageAddOnQuotaBucket {
	object := usageRecord(value)
	if object == nil {
		return nil
	}
	bucket := protocol.UsageAddOnQuotaBucket{DetailURL: assignUsageField[string](object, "detailUrl")}
	if quota := normalizeQuotaBucket(value); quota != nil {
		bucket.UsageQuotaBucket = *quota
	}
	if bucket == (protocol.UsageAddOnQuotaBucket{}) {
		return nil
	}
	return &bucket
}

func normalizeOrgResourcePackage(value json.RawMessage) *protocol.UsageOrgResourcePackage {
	object := usageRecord(value)
	if object == nil {
		return nil
	}
	bucket := protocol.UsageOrgResourcePackage{
		Used:       assignUsageField[float64](object, "used"),
		Cap:        assignUsageField[float64](object, "cap"),
		Remaining:  assignUsageField[float64](object, "remaining"),
		Percentage: assignUsageField[float64](object, "percentage"),
		Available:  assignUsageField[bool](object, "available"),
		Unit:       assignUsageField[string](object, "unit"),
	}
	if bucket == (protocol.UsageOrgResourcePackage{}) {
		return nil
	}
	return &bucket
}

// -------------------------------------------------------------------------
// TS 适配层: src/core/usage-normalize.ts  normalizeUsageInfo, normalizeSessionCreditsUsage
// -------------------------------------------------------------------------
// UsageNormalizer 将两项公共归一化挂接到 daemon 所需的最小方法契约。
type UsageNormalizer struct{}

func (UsageNormalizer) Normalize(usage, session json.RawMessage) *protocol.UsageInfo {
	accountUsage := normalizeUsageInfo(usage)
	sessionUsage := normalizeSessionCreditsUsage(session)
	if accountUsage == nil {
		if sessionUsage == nil {
			return nil
		}
		accountUsage = &protocol.UsageInfo{}
	}
	accountUsage.Session = sessionUsage
	return accountUsage
}
