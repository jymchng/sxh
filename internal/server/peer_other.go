//go:build !linux && !darwin

package server

import (
	"errors"
	"net"
)

func peerPID(net.Conn) int { return 0 }

// procStat: unknown on this platform, so env is refused.
func procStat(int) (procInfo, error) { return procInfo{}, errors.New("unsupported") }
