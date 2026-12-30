package k8s

import (
	"crypto/tls"
	"io"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/convox/convox/pkg/common"
	"github.com/convox/convox/pkg/structs"
	"github.com/convox/convox/pkg/validator"
	"github.com/convox/stdsdk"
	"github.com/pkg/errors"
)

func (p *Provider) Proxy(host string, port int, rw io.ReadWriter, opts structs.ProxyOptions) error {
	d := &net.Dialer{Timeout: 5 * time.Second, Control: validator.DenyLocal}
	addr := net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(port))

	var cn net.Conn
	var err error

	if common.DefaultBool(opts.TLS, false) {
		cn, err = tls.DialWithDialer(d, "tcp", addr, nil)
	} else {
		cn, err = d.Dial("tcp", addr)
	}
	if errors.Is(err, validator.ErrLocalAddress) {
		return structs.ErrBadRequest("invalid proxy host")
	}
	if err != nil {
		return errors.WithStack(err)
	}

	if err := stdsdk.CopyStreamToEachOther(cn, rw); err != nil {
		return errors.WithStack(err)
	}

	return nil
}
