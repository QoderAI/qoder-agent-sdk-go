package types

import (
	"encoding/json"
	"fmt"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

type ArtifactGroup struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type SessionArtifactBase struct {
	Path         string         `json:"path"`
	DisplayPath  string         `json:"displayPath"`
	Name         string         `json:"name"`
	Group        *ArtifactGroup `json:"group,omitempty"`
	RelativePath *string        `json:"relativePath,omitempty"`
	Size         *float64       `json:"size,omitempty"`
	MIME         *string        `json:"mime,omitempty"`
	Mtime        *float64       `json:"mtime,omitempty"`
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/artifacts.ts  SessionArtifact
// -------------------------------------------------------------------------
// 保留 presented 和 changed 分支，以及 changed 独有的变更字段。
type SessionArtifact interface {
	isSessionArtifact()
}

type PresentedSessionArtifact struct {
	SessionArtifactBase
	Kind utils.Literal[presentedArtifactKind] `json:"kind"`
}

type ChangedSessionArtifact struct {
	SessionArtifactBase
	Kind      utils.Literal[changedArtifactKind] `json:"kind"`
	Additions int                                `json:"additions"`
	Deletions int                                `json:"deletions"`
	IsNew     bool                               `json:"isNew"`
}

type presentedArtifactKind struct{}
type changedArtifactKind struct{}

func (presentedArtifactKind) JSONLiteral() string { return `"presented"` }
func (changedArtifactKind) JSONLiteral() string   { return `"changed"` }

func (PresentedSessionArtifact) isSessionArtifact() {}
func (ChangedSessionArtifact) isSessionArtifact()   {}

type ResolveSessionArtifactsResult struct {
	Artifacts []SessionArtifact `json:"artifacts"`
}

func (result *ResolveSessionArtifactsResult) UnmarshalJSON(data []byte) error {
	var raw struct {
		Artifacts []json.RawMessage `json:"artifacts"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.Artifacts == nil {
		return fmt.Errorf("session artifacts result requires an artifacts array")
	}
	artifacts := make([]SessionArtifact, 0, len(raw.Artifacts))
	for _, entry := range raw.Artifacts {
		var tag struct {
			Kind string `json:"kind"`
		}
		if err := json.Unmarshal(entry, &tag); err != nil {
			return err
		}
		var artifact SessionArtifact
		switch tag.Kind {
		case "presented":
			artifact = new(PresentedSessionArtifact)
		case "changed":
			artifact = new(ChangedSessionArtifact)
		default:
			return fmt.Errorf("unknown session artifact kind %q", tag.Kind)
		}
		if err := json.Unmarshal(entry, artifact); err != nil {
			return err
		}
		artifacts = append(artifacts, artifact)
	}
	result.Artifacts = artifacts
	return nil
}

// ResolveSessionArtifacts 返回宿主持有的 daemon 会话累计制品快照。
// 成功结果替换 CLI 快照，空列表清空快照，回调返回错误时继续使用 CLI 快照。
type ResolveSessionArtifacts func(localSessionID, cwd string) (ResolveSessionArtifactsResult, error)
