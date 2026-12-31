package session

import (
	"os"
	"path/filepath"
	"strconv"
	"unicode/utf16"

	"github.com/QoderAI/qoder-agent-sdk-go/cn/internal/core"
)

// 这些值与 qodercli 的 brand 和 paths 实现保持一致。
const (
	BRAND_CONFIG_DIR_INTERNAL = core.SDK_CONFIG_DIR_NAME
	ENV_HOME                  = core.SDK_CLI_HOME_ENV
	ENV_CONFIG_DIR            = core.SDK_CONFIG_DIR_ENV
	MAX_SANITIZED_LENGTH      = 200
)

func homedir() string {
	if override := os.Getenv(ENV_HOME); override != "" {
		return override
	}
	home, _ := os.UserHomeDir()
	return home
}

// GetConfigDir 返回 projects 的父目录。完整路径覆盖优先，其次取用户目录下默认的配置目录。
func GetConfigDir() string {
	if override := os.Getenv(ENV_CONFIG_DIR); override != "" {
		return override
	}
	return filepath.Join(homedir(), BRAND_CONFIG_DIR_INTERNAL)
}

func GetTranscriptProjectsDir() string {
	return filepath.Join(GetConfigDir(), "projects")
}

// -------------------------------------------------------------------------
// TS 适配层: src/session/transcript-paths.ts  djb2Hash, sanitizePath
// -------------------------------------------------------------------------
// 按 JS UTF-16 单元计量，哈希运算使用有符号 32 位溢出。
func djb2Hash(input []uint16) int32 {
	hash := int32(5381)
	for _, unit := range input {
		hash = (hash * 33) ^ int32(unit)
	}
	return hash
}

func SanitizePath(name string) string {
	units := utf16.Encode([]rune(name))
	sanitized := make([]byte, min(len(units), MAX_SANITIZED_LENGTH))
	for i, unit := range units[:len(sanitized)] {
		switch {
		case unit >= 'a' && unit <= 'z', unit >= 'A' && unit <= 'Z', unit >= '0' && unit <= '9':
			sanitized[i] = byte(unit)
		default:
			sanitized[i] = '-'
		}
	}
	if len(units) <= MAX_SANITIZED_LENGTH {
		return string(sanitized)
	}
	hash := int64(djb2Hash(units))
	if hash < 0 {
		hash = -hash
	}
	return string(sanitized) + "-" + strconv.FormatInt(hash, 36)
}
