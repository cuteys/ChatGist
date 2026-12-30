package format

import "strings"

// DisplayModel 展示用模型名，隐藏路由前缀只留模型本体
func DisplayModel(model string) string {
	if i := strings.Index(model, "/"); i >= 0 {
		return model[i+1:]
	}
	return model
}
