//go:build !windows

package api

// runningAsService: вне Windows понятия службы Windows нет, поле статуса всегда true («не применимо»).
var runningAsService = func() bool { return true }
