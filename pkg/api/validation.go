package api

import (
	"net/http"
	"regexp"
	"strings"

	"github.com/convox/convox/pkg/options"
	"github.com/convox/stdapi"
)

func (s *Server) AppCancelValidate(c *stdapi.Context) error {
	p := s.provider(c).WithContext(contextFrom(c))
	a, err := p.AppGet(c.Var("app"))
	if err != nil {
		return err
	}

	if a.Status != "updating" {
		return stdapi.Errorf(403, "app is not updating")
	}

	return nil
}

var appNamePattern = regexp.MustCompile(`^[a-z0-9-]+$`)

func (s *Server) AppLogsValidate(c *stdapi.Context) error {
	if !appNamePattern.MatchString(c.Var("app")) {
		return stdapi.Errorf(http.StatusBadRequest, "invalid app name")
	}

	return nil
}

func (s *Server) ProcessExecValidate(c *stdapi.Context) error {
	p := s.provider(c).WithContext(contextFrom(c))
	if _, err := p.AppGet(c.Var("app")); err != nil {
		return err
	}

	return nil
}

func (s *Server) ProcessRunValidate(c *stdapi.Context) error {
	p := s.provider(c).WithContext(contextFrom(c))
	if _, err := p.AppGet(c.Var("app")); err != nil {
		return err
	}

	return nil
}

func (s *Server) ReleasePromoteValidate(c *stdapi.Context) error {
	app := c.Var("app")
	p := s.provider(c).WithContext(contextFrom(c))
	a, err := p.AppGet(app)
	if err != nil {
		return err
	}

	if c.Form("force") != "true" && a.Status != "running" {
		return stdapi.Errorf(403, "app is currently updating")
	}

	r, err := p.ReleaseGet(app, c.Var("id"))
	if err != nil {
		return err
	}

	if strings.TrimSpace(r.Manifest) == "" {
		return stdapi.Errorf(http.StatusBadRequest, "can not promote a release with an empty manifest")
	}

	if a.Release != "" {
		or, err := p.ReleaseGet(app, a.Release)
		if err != nil {
			return err
		}

		if r.Created.Before(or.Created) {
			return stdapi.Errorf(http.StatusBadRequest, "can not promote an older release, try rollback")
		}
	}

	return nil
}

func (s *Server) SystemCostValidate(_ *stdapi.Context) error {
	if options.GetFeatureGates()[options.FeatureGateTid] {
		return stdapi.Errorf(http.StatusForbidden, "node pool cost is not available on this rack")
	}

	return nil
}
