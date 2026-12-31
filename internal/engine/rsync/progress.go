package rsync

import (
	"strconv"
	"strings"
)

type Progress struct {
	BytesTransferred int64
	Percent          float64
	TotalBytes       int64
}

// ParseProgress parses the stable numeric portion of rsync --info=progress2
// output. Rsync may update this line with carriage returns and may omit a
// total, so callers should treat every field as best-effort.
func ParseProgress(line string) (Progress, bool) {
	fields := strings.Fields(strings.TrimSpace(line))
	var progress Progress
	gotBytes, gotPercent := false, false
	for _, field := range fields {
		if strings.HasSuffix(field, "%") && !gotPercent {
			value, err := strconv.ParseFloat(strings.TrimSuffix(field, "%"), 64)
			if err == nil && value >= 0 && value <= 100 {
				progress.Percent = value
				gotPercent = true
			}
			continue
		}
		if !gotBytes {
			raw := strings.ReplaceAll(field, ",", "")
			raw = strings.TrimSuffix(raw, "B")
			raw = strings.TrimSuffix(raw, "b")
			value, err := strconv.ParseInt(raw, 10, 64)
			if err == nil && value >= 0 {
				progress.BytesTransferred = value
				gotBytes = true
			}
		}
	}
	if !gotBytes || !gotPercent {
		return Progress{}, false
	}
	if progress.Percent > 0 {
		progress.TotalBytes = int64(float64(progress.BytesTransferred) * 100 / progress.Percent)
	}
	return progress, true
}
