package types

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/utils"
)

type AgentInvocationIsolation string

const (
	AgentIsolationDefault  AgentInvocationIsolation = "default"
	AgentIsolationWorktree AgentInvocationIsolation = "worktree"
)

type AgentInput struct {
	Description     string                    `json:"description"`
	Prompt          string                    `json:"prompt"`
	SubagentType    *string                   `json:"subagent_type,omitempty"`
	Mode            *PermissionMode           `json:"mode,omitempty"`
	RunInBackground *bool                     `json:"run_in_background,omitempty"`
	Name            *string                   `json:"name,omitempty"`
	TeamName        *string                   `json:"team_name,omitempty"` // Deprecated: 忽略此值，具名队友使用会话的隐式团队。
	Isolation       *AgentInvocationIsolation `json:"isolation,omitempty"` // default 为本次调用关闭代理定义中的 worktree 隔离。
}
type AgentToolState string

const (
	AgentToolRunning   AgentToolState = "running"
	AgentToolCompleted AgentToolState = "completed"
	AgentToolError     AgentToolState = "error"
	AgentToolCancelled AgentToolState = "cancelled"
)

type AgentTerminateReason string

const (
	AgentTerminateError              AgentTerminateReason = "ERROR"
	AgentTerminateTimeout            AgentTerminateReason = "TIMEOUT"
	AgentTerminateGoal               AgentTerminateReason = "GOAL"
	AgentTerminateMaxTurns           AgentTerminateReason = "MAX_TURNS"
	AgentTerminateAborted            AgentTerminateReason = "ABORTED"
	AgentTerminateNoCompleteTaskCall AgentTerminateReason = "ERROR_NO_COMPLETE_TASK_CALL"
)

// -------------------------------------------------------------------------
// TS 适配层: src/types/tools.ts  AgentOutput, FileReadOutput, ToolInputSchemas, ToolOutputSchemas
// -------------------------------------------------------------------------
// 各分支实现包内标记方法，结构体零值自动提供固定的判别字段。
type agentResult struct{}
type asyncLaunched struct{}
type teammateSpawned struct{}
type inProcess struct{}
type literalTrue struct{}
type literalFalse struct{}

func (agentResult) JSONLiteral() string     { return `"agent-result"` }
func (asyncLaunched) JSONLiteral() string   { return `"async_launched"` }
func (teammateSpawned) JSONLiteral() string { return `"teammate_spawned"` }
func (inProcess) JSONLiteral() string       { return `"in-process"` }
func (literalTrue) JSONLiteral() string     { return "true" }
func (literalFalse) JSONLiteral() string    { return "false" }

type AgentToolCompletionResult struct {
	Kind               utils.Literal[agentResult] `json:"kind"`
	AgentID            *string                    `json:"agentId,omitempty"`
	AgentType          string                     `json:"agentType"`
	Content            string                     `json:"content"`
	State              AgentToolState             `json:"state"`
	APIError           *string                    `json:"apiError,omitempty"`
	TerminateReason    *AgentTerminateReason      `json:"terminateReason,omitempty"`
	TerminationDetails *struct {
		MaxTurns *int `json:"maxTurns,omitempty"`
	} `json:"terminationDetails,omitempty"`
	OutputPath      *string `json:"outputPath,omitempty"`
	TranscriptPath  *string `json:"transcriptPath,omitempty"`
	WorktreePath    *string `json:"worktreePath,omitempty"`
	WorktreeBranch  *string `json:"worktreeBranch,omitempty"`
	RemoteContextID *string `json:"remoteContextId,omitempty"`
	RemoteTaskID    *string `json:"remoteTaskId,omitempty"`
}
type AgentToolBackgroundLaunchResult struct {
	IsAsync           utils.Literal[literalTrue]   `json:"isAsync"`
	Status            utils.Literal[asyncLaunched] `json:"status"`
	AgentID           string                       `json:"agentId"`
	Description       string                       `json:"description"`
	ResolvedModel     *string                      `json:"resolvedModel,omitempty"`
	Prompt            string                       `json:"prompt"`
	OutputFile        string                       `json:"outputFile"`
	CanReadOutputFile *bool                        `json:"canReadOutputFile,omitempty"`
}
type AgentToolTeammateSpawnedResult struct {
	Status           utils.Literal[teammateSpawned] `json:"status"`
	Prompt           string                         `json:"prompt"`
	TeammateID       string                         `json:"teammate_id"`
	AgentID          string                         `json:"agent_id"`
	AgentType        *string                        `json:"agent_type,omitempty"`
	Model            *string                        `json:"model,omitempty"`
	Name             string                         `json:"name"`
	Color            *string                        `json:"color,omitempty"`
	TmuxSessionName  utils.Literal[inProcess]       `json:"tmux_session_name"`
	TmuxWindowName   utils.Literal[inProcess]       `json:"tmux_window_name"`
	TmuxPaneID       utils.Literal[inProcess]       `json:"tmux_pane_id"`
	TeamName         string                         `json:"team_name"`
	IsSplitpane      utils.Literal[literalFalse]    `json:"is_splitpane"`
	PlanModeRequired bool                           `json:"plan_mode_required"`
}
type AgentOutput interface {
	ToolOutputSchemas
	isAgentOutput()
}

func (AgentToolCompletionResult) isAgentOutput()       {}
func (AgentToolBackgroundLaunchResult) isAgentOutput() {}
func (AgentToolTeammateSpawnedResult) isAgentOutput()  {}

type BashInput struct {
	Command         string   `json:"command"`
	Timeout         *float64 `json:"timeout,omitempty"`
	Description     *string  `json:"description,omitempty"`
	RunInBackground *bool    `json:"run_in_background,omitempty"`
}
type backgrounded struct{}

func (backgrounded) JSONLiteral() string { return `"backgrounded"` }

type BashBackgroundReason string

const (
	BashBackgroundUser    BashBackgroundReason = "user"
	BashBackgroundModel   BashBackgroundReason = "model"
	BashBackgroundTimeout BashBackgroundReason = "timeout"
	BashBackgroundAuto    BashBackgroundReason = "auto"
)

type BashToolBackgroundLaunchResult struct {
	Kind                 utils.Literal[backgrounded] `json:"kind"`
	PID                  int                         `json:"pid"`
	TaskID               string                      `json:"taskId"`
	OutputFile           *string                     `json:"outputFile,omitempty"`
	Command              string                      `json:"command"`
	Stdout               *string                     `json:"stdout,omitempty"`
	InitialOutput        string                      `json:"initialOutput"`
	BackgroundReason     *BashBackgroundReason       `json:"backgroundReason,omitempty"`
	TelemetryExecutionID *string                     `json:"telemetryExecutionId,omitempty"`
	TotalLines           *int64                      `json:"totalLines,omitempty"`
	TotalBytes           *int64                      `json:"totalBytes,omitempty"`
}

// IsBashToolBackgroundLaunchResult 检查后台启动结果的字段，包括正整数 PID 和非负整数计数。
//
// -------------------------------------------------------------------------
// TS 适配层: src/types/tools.ts  isBashToolBackgroundLaunchResult
// -------------------------------------------------------------------------
// Go 将可序列化的结构和动态结果统一按 JSON 对象验证，序列化失败通过冻结签名中的 error 返回。
func IsBashToolBackgroundLaunchResult(value any) (bool, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return false, err
	}
	if raw = bytes.TrimSpace(raw); len(raw) == 0 || raw[0] != '{' {
		return false, nil
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(raw, &result); err != nil {
		return false, err
	}
	isString := func(field json.RawMessage) bool {
		var value *string
		return json.Unmarshal(field, &value) == nil && value != nil
	}
	isOptionalString := func(field json.RawMessage) bool {
		return len(field) == 0 || isString(field)
	}
	isOptionalMetric := func(field json.RawMessage) bool {
		if len(field) == 0 {
			return true
		}
		var value *float64
		return json.Unmarshal(field, &value) == nil && value != nil && *value >= 0 && math.Trunc(*value) == *value
	}
	var kind string
	var pid float64
	validReason := true
	if field := result["backgroundReason"]; len(field) > 0 {
		var reason BashBackgroundReason
		if err := json.Unmarshal(field, &reason); err != nil {
			return false, nil
		}
		validReason = reason == BashBackgroundUser || reason == BashBackgroundModel || reason == BashBackgroundTimeout || reason == BashBackgroundAuto
	}
	return json.Unmarshal(result["kind"], &kind) == nil &&
		kind == "backgrounded" &&
		json.Unmarshal(result["pid"], &pid) == nil &&
		pid > 0 &&
		math.Trunc(pid) == pid &&
		isString(result["taskId"]) &&
		isString(result["command"]) &&
		isString(result["initialOutput"]) &&
		isOptionalString(result["outputFile"]) &&
		isOptionalString(result["stdout"]) &&
		isOptionalString(result["telemetryExecutionId"]) &&
		isOptionalMetric(result["totalLines"]) &&
		isOptionalMetric(result["totalBytes"]) &&
		validReason, nil
}

type BashOutput struct {
	Stdout      string `json:"stdout"`
	Stderr      string `json:"stderr"`
	ExitCode    int    `json:"exitCode"`
	Interrupted *bool  `json:"interrupted,omitempty"`
}

type FileReadInput struct {
	FilePath string  `json:"file_path"`
	Offset   *int    `json:"offset,omitempty"`
	Limit    *int    `json:"limit,omitempty"`
	Pages    *string `json:"pages,omitempty"`
}
type fileText struct{}
type fileImage struct{}
type fileBase64 struct{}
type fileNotebook struct{}
type filePdf struct{}
type fileParts struct{}
type fileUnchanged struct{}

func (fileText) JSONLiteral() string      { return `"text"` }
func (fileImage) JSONLiteral() string     { return `"image"` }
func (fileBase64) JSONLiteral() string    { return `"base64"` }
func (fileNotebook) JSONLiteral() string  { return `"notebook"` }
func (filePdf) JSONLiteral() string       { return `"pdf"` }
func (fileParts) JSONLiteral() string     { return `"parts"` }
func (fileUnchanged) JSONLiteral() string { return `"file_unchanged"` }

type FileReadOutputText struct {
	Type       utils.Literal[fileText] `json:"type"`
	Text       string                  `json:"text"`
	FilePath   string                  `json:"file_path"`
	TotalLines *int                    `json:"totalLines,omitempty"`
}
type FileReadImageSource struct {
	Type      utils.Literal[fileBase64] `json:"type"`
	MediaType string                    `json:"media_type"`
	Data      string                    `json:"data"`
}
type FileReadOutputImage struct {
	Type     utils.Literal[fileImage] `json:"type"`
	Source   FileReadImageSource      `json:"source"`
	FilePath string                   `json:"file_path"`
}
type NotebookCellKind string

const (
	NotebookCellCode     NotebookCellKind = "code"
	NotebookCellMarkdown NotebookCellKind = "markdown"
	NotebookCellRaw      NotebookCellKind = "raw"
)

type FileReadNotebookCell struct {
	CellNumber int              `json:"cell_number"`
	CellType   NotebookCellKind `json:"cell_type"`
	Source     string           `json:"source"`
	Outputs    *[]string        `json:"outputs,omitempty"`
}
type FileReadOutputNotebook struct {
	Type     utils.Literal[fileNotebook] `json:"type"`
	Cells    []FileReadNotebookCell      `json:"cells"`
	FilePath string                      `json:"file_path"`
}
type FileReadPage struct {
	PageNumber int    `json:"page_number"`
	Content    string `json:"content"`
}
type FileReadOutputPdf struct {
	Type       utils.Literal[filePdf] `json:"type"`
	Pages      []FileReadPage         `json:"pages"`
	FilePath   string                 `json:"file_path"`
	TotalPages int                    `json:"totalPages"`
}
type FileReadPart interface{ isFileReadPart() }
type FileReadTextPart struct {
	Type utils.Literal[fileText] `json:"type"`
	Text string                  `json:"text"`
}
type FileReadImagePart struct {
	Type   utils.Literal[fileImage] `json:"type"`
	Source FileReadImageSource      `json:"source"`
}

func (FileReadTextPart) isFileReadPart()  {}
func (FileReadImagePart) isFileReadPart() {}

type FileReadOutputParts struct {
	Type     utils.Literal[fileParts] `json:"type"`
	Parts    []FileReadPart           `json:"parts"`
	FilePath string                   `json:"file_path"`
}

func (p *FileReadOutputParts) UnmarshalJSON(data []byte) error {
	type fields FileReadOutputParts
	var wire struct {
		fields
		Parts []json.RawMessage `json:"parts"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	parts := make([]FileReadPart, 0, len(wire.Parts))
	for _, raw := range wire.Parts {
		var tag struct {
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &tag); err != nil {
			return err
		}
		var part FileReadPart
		switch tag.Type {
		case "text":
			part = new(FileReadTextPart)
		case "image":
			part = new(FileReadImagePart)
		default:
			return fmt.Errorf("unknown file read part type %q", tag.Type)
		}
		if err := json.Unmarshal(raw, part); err != nil {
			return err
		}
		parts = append(parts, part)
	}
	wire.fields.Parts = parts
	*p = FileReadOutputParts(wire.fields)
	return nil
}

type FileReadOutputUnchanged struct {
	Type     utils.Literal[fileUnchanged] `json:"type"`
	FilePath string                       `json:"file_path"`
	Message  string                       `json:"message"`
}
type FileReadOutput interface {
	ToolOutputSchemas
	isFileReadOutput()
}

func (FileReadOutputText) isFileReadOutput()      {}
func (FileReadOutputImage) isFileReadOutput()     {}
func (FileReadOutputNotebook) isFileReadOutput()  {}
func (FileReadOutputPdf) isFileReadOutput()       {}
func (FileReadOutputParts) isFileReadOutput()     {}
func (FileReadOutputUnchanged) isFileReadOutput() {}

type FileEditInput struct {
	FilePath   string `json:"file_path"`
	OldString  string `json:"old_string"`
	NewString  string `json:"new_string"`
	ReplaceAll *bool  `json:"replace_all,omitempty"`
}
type FileEditOutput struct {
	Success  bool    `json:"success"`
	FilePath string  `json:"file_path"`
	Diff     *string `json:"diff,omitempty"`
	Error    *string `json:"error,omitempty"`
}
type FileWriteInput struct {
	FilePath string `json:"file_path"`
	Content  string `json:"content"`
}
type FileWriteOutput struct {
	Success      bool    `json:"success"`
	FilePath     string  `json:"file_path"`
	BytesWritten *int    `json:"bytesWritten,omitempty"`
	Error        *string `json:"error,omitempty"`
}
type GlobInput struct {
	Pattern string  `json:"pattern"`
	Path    *string `json:"path,omitempty"`
}
type GlobOutput struct {
	Files        []string `json:"files"`
	TotalMatches int      `json:"totalMatches"`
	Truncated    *bool    `json:"truncated,omitempty"`
}
type GrepOutputMode string

const (
	GrepOutputContent          GrepOutputMode = "content"
	GrepOutputFilesWithMatches GrepOutputMode = "files_with_matches"
	GrepOutputCount            GrepOutputMode = "count"
)

// -------------------------------------------------------------------------
// TS 适配层: src/types/tools.ts  GrepInput
// -------------------------------------------------------------------------
// Go 字段名描述开关含义，JSON 标签保留 TS 的 -A、-B、-C、-i 和 -n。
type GrepInput struct {
	Pattern       string          `json:"pattern"`
	Path          *string         `json:"path,omitempty"`
	Glob          *string         `json:"glob,omitempty"`
	Type          *string         `json:"type,omitempty"`
	OutputMode    *GrepOutputMode `json:"output_mode,omitempty"`
	HeadLimit     *int            `json:"head_limit,omitempty"`
	Offset        *int            `json:"offset,omitempty"`
	Context       *int            `json:"context,omitempty"`
	AfterContext  *int            `json:"-A,omitempty"`
	BeforeContext *int            `json:"-B,omitempty"`
	AroundContext *int            `json:"-C,omitempty"`
	IgnoreCase    *bool           `json:"-i,omitempty"`
	LineNumber    *bool           `json:"-n,omitempty"`
	Multiline     *bool           `json:"multiline,omitempty"`
}
type GrepOutput struct {
	Results    string `json:"results"`
	MatchCount int    `json:"matchCount"`
	Truncated  *bool  `json:"truncated,omitempty"`
}
type WebFetchInput struct {
	URL    string `json:"url"`
	Prompt string `json:"prompt"`
}
type WebFetchOutput struct {
	Content     string  `json:"content"`
	URL         string  `json:"url"`
	StatusCode  *int    `json:"statusCode,omitempty"`
	Error       *string `json:"error,omitempty"`
	RedirectURL *string `json:"redirectUrl,omitempty"`
}
type WebSearchInput struct {
	Query          string    `json:"query"`
	AllowedDomains *[]string `json:"allowed_domains,omitempty"`
	BlockedDomains *[]string `json:"blocked_domains,omitempty"`
}
type WebSearchResult struct {
	Title   string `json:"title"`
	URL     string `json:"url"`
	Snippet string `json:"snippet"`
}
type WebSearchOutput struct {
	Results []WebSearchResult `json:"results"`
	Query   string            `json:"query"`
}
type AskUserQuestionInput struct {
	Question string    `json:"question"`
	Options  *[]string `json:"options,omitempty"`
	Default  *string   `json:"default,omitempty"`
}
type AskUserQuestionOutput struct {
	Answer string `json:"answer"`
}
type AskUserQuestionOption struct {
	Label       string  `json:"label"`
	Description string  `json:"description"`
	Preview     *string `json:"preview,omitempty"`
}
type AskUserQuestion struct {
	Question    string                  `json:"question"`
	Header      string                  `json:"header"`
	MultiSelect *bool                   `json:"multiSelect,omitempty"`
	Options     []AskUserQuestionOption `json:"options"`
}
type AskUserQuestionAsyncInput struct {
	Questions []AskUserQuestion `json:"questions"`
}
type published struct{}

func (published) JSONLiteral() string { return `"published"` }

type AskUserQuestionAsyncOutput struct {
	Status    utils.Literal[published] `json:"status"`
	Questions []AskUserQuestion        `json:"questions"`
}
type SleepInput struct {
	DurationMS int64 `json:"duration_ms"`
}
type SleepReason string

const (
	SleepReasonInput   SleepReason = "input"
	SleepReasonTimeout SleepReason = "timeout"
)

type SleepOutput struct {
	Reason    SleepReason `json:"reason"`
	ElapsedMS int64       `json:"elapsedMs"`
}

type NotebookEditCellType string

const (
	NotebookEditCellCode     NotebookEditCellType = "code"
	NotebookEditCellMarkdown NotebookEditCellType = "markdown"
)

type NotebookEditMode string

const (
	NotebookEditReplace NotebookEditMode = "replace"
	NotebookEditInsert  NotebookEditMode = "insert"
	NotebookEditDelete  NotebookEditMode = "delete"
)

type NotebookEditInput struct {
	NotebookPath string                `json:"notebook_path"`
	CellID       *string               `json:"cell_id,omitempty"`
	CellType     *NotebookEditCellType `json:"cell_type,omitempty"`
	NewSource    string                `json:"new_source"`
	EditMode     *NotebookEditMode     `json:"edit_mode,omitempty"`
}
type NotebookEditOutput struct {
	Success      bool    `json:"success"`
	NotebookPath string  `json:"notebook_path"`
	Error        *string `json:"error,omitempty"`
}
type TaskStopInput struct {
	TaskID string `json:"task_id"`
}
type TaskStopOutput struct {
	Message  string  `json:"message"`
	TaskID   string  `json:"task_id"`
	TaskType string  `json:"task_type"`
	Command  *string `json:"command,omitempty"`
}
type TaskCreateInput struct {
	Subject     string          `json:"subject"`
	Description string          `json:"description"`
	ActiveForm  *string         `json:"activeForm,omitempty"`
	Metadata    *map[string]any `json:"metadata,omitempty"`
}
type TaskCreateOutput struct {
	Task struct {
		ID      string `json:"id"`
		Subject string `json:"subject"`
	} `json:"task"`
}
type TaskGetInput struct {
	TaskID string `json:"taskId"`
}
type TaskStatus string

const (
	TaskStatusPending    TaskStatus = "pending"
	TaskStatusInProgress TaskStatus = "in_progress"
	TaskStatusCompleted  TaskStatus = "completed"
)

type TaskGetOutput struct {
	Task *struct {
		ID          string     `json:"id"`
		Subject     string     `json:"subject"`
		Description string     `json:"description"`
		Status      TaskStatus `json:"status"`
		Blocks      []string   `json:"blocks"`
		BlockedBy   []string   `json:"blockedBy"`
	} `json:"task"` // 未找到时为 null。
}

// -------------------------------------------------------------------------
// TS 适配层: src/types/tools.ts  TaskGetOutput.task
// -------------------------------------------------------------------------
// task 是必须出现的可空字段，null 表示未找到任务。
func (r *TaskGetOutput) UnmarshalJSON(data []byte) error {
	var wire struct {
		Task json.RawMessage `json:"task"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	if len(wire.Task) == 0 {
		return fmt.Errorf("task get output requires task")
	}
	var decoded TaskGetOutput
	if err := json.Unmarshal(wire.Task, &decoded.Task); err != nil {
		return err
	}
	*r = decoded
	return nil
}

type TaskUpdateStatus string

const (
	TaskUpdatePending    TaskUpdateStatus = "pending"
	TaskUpdateInProgress TaskUpdateStatus = "in_progress"
	TaskUpdateCompleted  TaskUpdateStatus = "completed"
	TaskUpdateDeleted    TaskUpdateStatus = "deleted"
)

type TaskUpdateInput struct {
	TaskID       string            `json:"taskId"`
	Subject      *string           `json:"subject,omitempty"`
	Description  *string           `json:"description,omitempty"`
	ActiveForm   *string           `json:"activeForm,omitempty"`
	Status       *TaskUpdateStatus `json:"status,omitempty"`
	AddBlocks    *[]string         `json:"addBlocks,omitempty"`
	AddBlockedBy *[]string         `json:"addBlockedBy,omitempty"`
	Owner        *string           `json:"owner,omitempty"`
	Metadata     *map[string]any   `json:"metadata,omitempty"`
}
type TaskUpdateOutput struct {
	Success       bool     `json:"success"`
	TaskID        string   `json:"taskId"`
	UpdatedFields []string `json:"updatedFields"`
	Error         *string  `json:"error,omitempty"`
	StatusChange  *struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"statusChange,omitempty"`
}
type TaskListInput struct{}
type TaskListEntry struct {
	ID        string     `json:"id"`
	Subject   string     `json:"subject"`
	Status    TaskStatus `json:"status"`
	Owner     *string    `json:"owner,omitempty"`
	BlockedBy []string   `json:"blockedBy"`
}
type TaskListOutput struct {
	Tasks []TaskListEntry `json:"tasks"`
}
type ExitPlanModeInput struct {
	Confirm *bool `json:"confirm,omitempty"`
}
type ExitPlanModeOutput struct {
	Success bool    `json:"success"`
	Error   *string `json:"error,omitempty"`
}
type ConfigAction string

const (
	ConfigActionGet  ConfigAction = "get"
	ConfigActionSet  ConfigAction = "set"
	ConfigActionList ConfigAction = "list"
)

type ConfigInput struct {
	Action ConfigAction    `json:"action"`
	Key    *string         `json:"key,omitempty"`
	Value  json.RawMessage `json:"value,omitempty"`
	Scope  *SettingSource  `json:"scope,omitempty"`
}
type ConfigOutput struct {
	Success bool            `json:"success"`
	Value   json.RawMessage `json:"value,omitempty"`
	Values  *map[string]any `json:"values,omitempty"`
	Error   *string         `json:"error,omitempty"`
}
type EnterWorktreeInput struct {
	Name *string `json:"name,omitempty"` // 按名称创建或恢复受管理的 worktree。
	Path *string `json:"path,omitempty"` // 进入已有且已注册的 Git worktree。
}

// EnterWorktreeOutput 对应配套 CLI 1.1.27 起的结构化成功结果，失败通过工具结果的 is_error 和 content 表示。
type EnterWorktreeOutput struct {
	WorktreePath   string  `json:"worktreePath"`
	WorktreeBranch *string `json:"worktreeBranch,omitempty"`
	Message        string  `json:"message"`
}
type ExitWorktreeAction string

const (
	ExitWorktreeKeep   ExitWorktreeAction = "keep"
	ExitWorktreeRemove ExitWorktreeAction = "remove"
)

type ExitWorktreeInput struct {
	Action         ExitWorktreeAction `json:"action"`
	DiscardChanges *bool              `json:"discard_changes,omitempty"`
}

// ExitWorktreeOutput 是成功结果。失败通过工具结果的 is_error 和 content 表示。
type ExitWorktreeOutput struct {
	Action           ExitWorktreeAction `json:"action"`
	OriginalCWD      string             `json:"originalCwd"`
	WorktreePath     string             `json:"worktreePath"`
	WorktreeBranch   *string            `json:"worktreeBranch,omitempty"`
	TmuxSessionName  *string            `json:"tmuxSessionName,omitempty"`  // 为后续版本保留，当前 CLI 不填充。
	DiscardedFiles   *int               `json:"discardedFiles,omitempty"`   // 为后续版本保留，当前 CLI 不填充。
	DiscardedCommits *int               `json:"discardedCommits,omitempty"` // 为后续版本保留，当前 CLI 不填充。
	Message          string             `json:"message"`
}
type TodoPriority string

const (
	TodoPriorityLow    TodoPriority = "low"
	TodoPriorityMedium TodoPriority = "medium"
	TodoPriorityHigh   TodoPriority = "high"
)

type TodoWriteItem struct {
	ID       *string       `json:"id,omitempty"`
	Content  string        `json:"content"`
	Status   TaskStatus    `json:"status"`
	Priority *TodoPriority `json:"priority,omitempty"`
}
type TodoWriteInput struct {
	Todos []TodoWriteItem `json:"todos"`
}
type TodoWriteResultItem struct {
	ID       string        `json:"id"`
	Content  string        `json:"content"`
	Status   TaskStatus    `json:"status"`
	Priority *TodoPriority `json:"priority,omitempty"`
}
type TodoWriteOutput struct {
	Success bool                  `json:"success"`
	Todos   []TodoWriteResultItem `json:"todos"`
	Error   *string               `json:"error,omitempty"`
}
type ListMcpResourcesInput struct {
	ServerName string `json:"server_name"`
}
type ListedMcpResource struct {
	URI         string  `json:"uri"`
	Name        string  `json:"name"`
	Description *string `json:"description,omitempty"`
	MimeType    *string `json:"mimeType,omitempty"`
}
type ListMcpResourcesOutput struct {
	Resources  []ListedMcpResource `json:"resources"`
	ServerName string              `json:"server_name"`
}
type ReadMcpResourceInput struct {
	ServerName string `json:"server_name"`
	URI        string `json:"uri"`
}
type McpInput struct {
	ServerName string          `json:"server_name"`
	ToolName   string          `json:"tool_name"`
	Arguments  *map[string]any `json:"arguments,omitempty"`
}
type McpOutput struct {
	Content json.RawMessage `json:"content"`
	IsError *bool           `json:"isError,omitempty"`
}

type ToolInputSchemas interface{ isToolInputSchema() }

func (AgentInput) isToolInputSchema()                {}
func (BashInput) isToolInputSchema()                 {}
func (FileReadInput) isToolInputSchema()             {}
func (FileEditInput) isToolInputSchema()             {}
func (FileWriteInput) isToolInputSchema()            {}
func (GlobInput) isToolInputSchema()                 {}
func (GrepInput) isToolInputSchema()                 {}
func (WebFetchInput) isToolInputSchema()             {}
func (WebSearchInput) isToolInputSchema()            {}
func (AskUserQuestionInput) isToolInputSchema()      {}
func (AskUserQuestionAsyncInput) isToolInputSchema() {}
func (SleepInput) isToolInputSchema()                {}
func (NotebookEditInput) isToolInputSchema()         {}
func (TaskStopInput) isToolInputSchema()             {}
func (TaskCreateInput) isToolInputSchema()           {}
func (TaskGetInput) isToolInputSchema()              {}
func (TaskUpdateInput) isToolInputSchema()           {}
func (TaskListInput) isToolInputSchema()             {}
func (ExitPlanModeInput) isToolInputSchema()         {}
func (ConfigInput) isToolInputSchema()               {}
func (EnterWorktreeInput) isToolInputSchema()        {}
func (ExitWorktreeInput) isToolInputSchema()         {}
func (TodoWriteInput) isToolInputSchema()            {}
func (ListMcpResourcesInput) isToolInputSchema()     {}
func (ReadMcpResourceInput) isToolInputSchema()      {}
func (McpInput) isToolInputSchema()                  {}

type ToolOutputSchemas interface{ isToolOutputSchema() }

func (AgentToolCompletionResult) isToolOutputSchema()       {}
func (AgentToolBackgroundLaunchResult) isToolOutputSchema() {}
func (AgentToolTeammateSpawnedResult) isToolOutputSchema()  {}
func (BashToolBackgroundLaunchResult) isToolOutputSchema()  {}
func (BashOutput) isToolOutputSchema()                      {}
func (FileReadOutputText) isToolOutputSchema()              {}
func (FileReadOutputImage) isToolOutputSchema()             {}
func (FileReadOutputNotebook) isToolOutputSchema()          {}
func (FileReadOutputPdf) isToolOutputSchema()               {}
func (FileReadOutputParts) isToolOutputSchema()             {}
func (FileReadOutputUnchanged) isToolOutputSchema()         {}
func (FileEditOutput) isToolOutputSchema()                  {}
func (FileWriteOutput) isToolOutputSchema()                 {}
func (GlobOutput) isToolOutputSchema()                      {}
func (GrepOutput) isToolOutputSchema()                      {}
func (WebFetchOutput) isToolOutputSchema()                  {}
func (WebSearchOutput) isToolOutputSchema()                 {}
func (AskUserQuestionOutput) isToolOutputSchema()           {}
func (AskUserQuestionAsyncOutput) isToolOutputSchema()      {}
func (SleepOutput) isToolOutputSchema()                     {}
func (NotebookEditOutput) isToolOutputSchema()              {}
func (TaskStopOutput) isToolOutputSchema()                  {}
func (TaskCreateOutput) isToolOutputSchema()                {}
func (TaskGetOutput) isToolOutputSchema()                   {}
func (TaskUpdateOutput) isToolOutputSchema()                {}
func (TaskListOutput) isToolOutputSchema()                  {}
func (ExitPlanModeOutput) isToolOutputSchema()              {}
func (ConfigOutput) isToolOutputSchema()                    {}
func (EnterWorktreeOutput) isToolOutputSchema()             {}
func (ExitWorktreeOutput) isToolOutputSchema()              {}
func (TodoWriteOutput) isToolOutputSchema()                 {}
func (ListMcpResourcesOutput) isToolOutputSchema()          {}
func (McpOutput) isToolOutputSchema()                       {}
