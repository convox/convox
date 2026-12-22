package common

import (
	"fmt"
	"regexp"
	"strings"
)

const dockerImageSource = `(?i)^docker-image(\+blob)?://`

var ecrHost = regexp.MustCompile(`^(\d+)\.dkr[.-]ecr(?:-fips)?\.([a-z0-9-]+)\.`)

// AppRepositoryRules returns expressions for BuildKit image sources: the registry path that holds an app's repository, and the repository itself.
func AppRepositoryRules(repository string) (string, string) {
	host, path, _ := strings.Cut(repository, "/")
	base := path[:strings.LastIndex(path, "/")+1]

	hp := regexp.QuoteMeta(host)
	if m := ecrHost.FindStringSubmatch(host); m != nil {
		hp = fmt.Sprintf(`%s\.dkr[.-]ecr(-fips)?\.%s\.[a-z.]+`, m[1], m[2])
	}

	source := dockerImageSource + hp + `(:443)?/`

	return source + regexp.QuoteMeta(base), source + regexp.QuoteMeta(path) + `([:@]|$)`
}

// OtherAppImage reports whether image is in the registry path that holds an app's repository, but not in the repository.
func OtherAppImage(image, repository string) bool {
	rack, own := AppRepositoryRules(repository)
	source := "docker-image://" + image

	return regexp.MustCompile(rack).MatchString(source) && !regexp.MustCompile(own).MatchString(source)
}
