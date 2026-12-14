package logging

import (
	"os"
	"syscall"
	"time"
)

// createTime returns the time of the last status change of the file. If the
// file system gives no Linux status, it returns the time of the last write.
func (l *LogFile) createTime(stat os.FileInfo) time.Time {
	st, ok := stat.Sys().(*syscall.Stat_t)
	if !ok {
		return stat.ModTime()
	}
	// Sec and Nsec are int32 on 32-bit platforms.
	return time.Unix(int64(st.Ctim.Sec), int64(st.Ctim.Nsec)) //nolint:unconvert // Sec and Nsec are int32 on 32-bit platforms.
}
