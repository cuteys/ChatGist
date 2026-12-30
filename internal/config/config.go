package config

import (
	"log"
	"os"
	"strconv"
	"strings"
)

type Config struct {
	TelegramBotToken         string
	SecretTelegramAPIToken   string
	AIAPIKey                 string
	AIModel                  string
	AIBaseURL                string
	AdminUserIDs             []string
	SystemPromptSummary      string
	SystemPromptAsk          string
	LimitSummary             int
	LimitAsk                 int
	LimitQuery               int
	UserDailyLimit           int
	LimitGroupMessages       int
	LimitGroupImages         int
	ReasoningEffort          string
	ReasoningFallback        bool
	LimitRequestImages       int
	SummaryChunkSize         int
	SummaryChunkInterval     int
	DailySummaryEnabled      bool
	SystemPromptSummaryChunk string
	DBPath                   string
	Mode                     string // 运行模式：polling 或 webhook
	Port                     string
	WebhookURL               string
	CronEnabled              bool
	CronHourBeijing          int
}

func getEnv(key, defaultVal string) string {
	if val := os.Getenv(key); val != "" {
		return val
	}
	return defaultVal
}

func getEnvInt(key string, defaultVal int) int {
	val := os.Getenv(key)
	if val == "" {
		return defaultVal
	}
	i, err := strconv.Atoi(strings.TrimSpace(val))
	if err != nil {
		log.Printf("[Config] invalid int for %s: %q, using default %d", key, val, defaultVal)
		return defaultVal
	}
	return i
}

func getEnvBool(key string, defaultVal bool) bool {
	val := os.Getenv(key)
	if val == "" {
		return defaultVal
	}
	switch strings.ToLower(strings.TrimSpace(val)) {
	case "true", "1", "yes":
		return true
	case "false", "0", "no":
		return false
	}
	log.Printf("[Config] invalid bool for %s: %q, using default %v", key, val, defaultVal)
	return defaultVal
}

func Load() *Config {
	adminRaw := getEnv("ADMIN_USER_IDS", getEnv("ADMIN_USER_ID", ""))
	var adminIDs []string
	for _, id := range strings.Split(adminRaw, ",") {
		trimmed := strings.TrimSpace(id)
		if trimmed != "" {
			adminIDs = append(adminIDs, trimmed)
		}
	}

	apiKey := getEnv("AI_API_KEY", getEnv("OPENAI_API_KEY", getEnv("GEMINI_API_KEY", "")))
	model := getEnv("AI_MODEL", getEnv("MODEL", "gpt-4o-mini"))
	baseURL := getEnv("AI_BASE_URL", getEnv("BASE_URL", ""))

	groupMsgLimit := getEnvInt("LIMIT_GROUP_MESSAGES", getEnvInt("GROUP_MESSAGE_LIMIT", 3000))
	groupImgLimit := getEnvInt("LIMIT_GROUP_IMAGES", getEnvInt("GROUP_IMAGE_LIMIT", 100))

	return &Config{
		TelegramBotToken:         getEnv("TELEGRAM_BOT_TOKEN", ""),
		SecretTelegramAPIToken:   getEnv("SECRET_TELEGRAM_API_TOKEN", ""),
		AIAPIKey:                 apiKey,
		AIModel:                  model,
		AIBaseURL:                baseURL,
		AdminUserIDs:             adminIDs,
		SystemPromptSummary:      getEnv("SYSTEM_PROMPT_SUMMARY", ""),
		SystemPromptAsk:          getEnv("SYSTEM_PROMPT_ASK", ""),
		LimitSummary:             getEnvInt("LIMIT_SUMMARY", 5),
		LimitAsk:                 getEnvInt("LIMIT_ASK", 5),
		LimitQuery:               getEnvInt("LIMIT_QUERY", 20),
		UserDailyLimit:           getEnvInt("USER_DAILY_LIMIT", 0),
		LimitGroupMessages:       groupMsgLimit,
		LimitGroupImages:         groupImgLimit,
		ReasoningEffort:          getEnv("REASONING_EFFORT", "medium"),
		ReasoningFallback:        getEnvBool("REASONING_FALLBACK", true),
		LimitRequestImages:       getEnvInt("LIMIT_REQUEST_IMAGES", 10),
		SummaryChunkSize:         getEnvInt("SUMMARY_CHUNK_SIZE", 300),
		SummaryChunkInterval:     getEnvInt("SUMMARY_CHUNK_INTERVAL", 5),
		DailySummaryEnabled:      getEnvBool("SUMMARY_DAILY_ENABLED", true),
		SystemPromptSummaryChunk: getEnv("SYSTEM_PROMPT_SUMMARY_CHUNK", ""),
		DBPath:                   getEnv("DB_PATH", "/app/data/sqlite.db"),
		Mode:                     strings.ToLower(getEnv("MODE", "polling")),
		Port:                     getEnv("PORT", "8080"),
		WebhookURL:               getEnv("WEBHOOK_URL", ""),
		CronEnabled:              getEnvBool("CRON_ENABLED", true),
		CronHourBeijing:          getEnvInt("CRON_HOUR_BEIJING", 0),
	}
}
