//go:build !unix

package settings

func canWrite(string) bool { return false }
