//go:build !windows

package service

/*
Unix 侧：^C 由 PTY 行规程自己变成 SIGINT，不需要额外动作。
*/

/* interruptForeground 在 Unix 上无事可做（PTY 已把 0x03 转成 SIGINT）。 */
func interruptForeground(_ int) int { return 0 }

/* cdCommand 是在 shell 里切目录的一条命令（单引号包住可能含空格的路径）。 */
func cdCommand(dir string) string { return "cd " + shQuote(dir) }
