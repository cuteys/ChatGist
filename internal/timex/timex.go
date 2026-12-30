package timex

import "time"

var cst = loadCST()

func loadCST() *time.Location {
	if loc, err := time.LoadLocation("Asia/Shanghai"); err == nil {
		return loc
	}
	return time.FixedZone("CST", 8*3600)
}

// Location 东八区时区，容器缺少时区数据时回落到固定偏移
func Location() *time.Location {
	return cst
}
