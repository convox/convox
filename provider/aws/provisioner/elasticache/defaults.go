package elasticache

func (p *Provisioner) ApplyReplicationGroupInstallDefaults(options map[string]string) error {
	if _, has := options[ParamPort]; !has {
		options[ParamPort] = DefaultCachePort(options[ParamEngine])
	}

	return nil
}

func (p *Provisioner) ApplyCacheClusterInstallDefaults(options map[string]string) error {
	if _, has := options[ParamPort]; !has {
		options[ParamPort] = DefaultCachePort(options[ParamEngine])
	}

	return nil
}

func DefaultCachePort(engine string) string {
	switch engine {
	case "redis":
		return "6379"
	case "memcached":
		return "11211"
	default:
		return "8080"
	}
}
