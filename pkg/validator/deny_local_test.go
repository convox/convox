package validator_test

import (
	"net"
	"testing"

	"github.com/convox/convox/pkg/validator"
	"github.com/stretchr/testify/require"
)

func TestDenyLocal(t *testing.T) {
	refused := []string{
		"127.0.0.1:80",
		"127.8.8.8:80",
		"[::1]:80",
		"0.0.0.0:80",
		"[::]:80",
		"169.254.169.254:80",
		"169.254.170.23:80",
		"[fe80::1%eth0]:80",
		"224.0.0.1:80",
		"[ff02::1]:80",
		"[::ffff:127.0.0.1]:80",
		"[::ffff:169.254.169.254]:80",
	}
	for _, addr := range refused {
		require.ErrorIs(t, validator.DenyLocal("tcp", addr, nil), validator.ErrLocalAddress, addr)
	}

	allowed := []string{
		"10.0.0.1:5432",
		"172.20.0.10:80",
		"192.168.1.1:80",
		"100.64.0.1:80",
		"169.254.171.10:443",
		"[fd00::1]:80",
		"203.0.113.1:443",
		"[2606:4700:4700::1111]:443",
	}
	for _, addr := range allowed {
		require.NoError(t, validator.DenyLocal("tcp", addr, nil), addr)
	}

	for _, addr := range []string{"", ":80", "example.com:80"} {
		require.Error(t, validator.DenyLocal("tcp", addr, nil), addr)
	}
}

func TestDenyBlocked(t *testing.T) {
	refused := []string{
		"10.0.0.1:443",
		"172.20.0.10:80",
		"192.168.1.1:80",
		"100.64.0.1:80",
		"[fd00::1]:80",
		"[::ffff:10.0.0.1]:80",
		"127.0.0.1:80",
		"0.0.0.0:80",
		"169.254.169.254:80",
		"169.254.171.10:443",
		"[fe80::1%eth0]:80",
	}
	for _, addr := range refused {
		require.ErrorIs(t, validator.DenyBlocked("tcp", addr, nil), validator.ErrBlockedAddress, addr)
	}

	for _, addr := range []string{"203.0.113.1:443", "[2606:4700:4700::1111]:443"} {
		require.NoError(t, validator.DenyBlocked("tcp", addr, nil), addr)
	}

	for _, addr := range []string{"", ":80", "example.com:80"} {
		require.Error(t, validator.DenyBlocked("tcp", addr, nil), addr)
	}
}

func TestIsLocalIP(t *testing.T) {
	require.True(t, validator.IsLocalIP(net.ParseIP("169.254.171.10")))
	require.False(t, validator.IsLocalIP(net.ParseIP("10.0.0.1")))
	require.False(t, validator.IsLocalIP(net.ParseIP("fd00::1")))
}
