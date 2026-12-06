package web

import (
	"net/url"
	"regexp"
	"strings"
)

// Preapproved hosts: Claude Code 2.1.336 fetches these documentation
// sites without asking (permission decision "Preapproved host"), lets the
// secondary model quote them more freely, and returns their text/markdown
// pages of under 100000 characters as they are. An entry with a path
// covers that path and everything below it.
var preapprovedEntries = []string{
	"platform.claude.com", "code.claude.com", "claude.dev", "www.claude.dev", "claude.com/docs",
	"modelcontextprotocol.io", "github.com/anthropics", "github.com/anthropic-experimental",
	"raw.githubusercontent.com/anthropics", "raw.githubusercontent.com/anthropic-experimental",
	"agentskills.io", "docs.python.org", "en.cppreference.com", "docs.oracle.com", "learn.microsoft.com",
	"developer.mozilla.org", "go.dev/doc", "go.dev/ref", "www.php.net", "docs.swift.org", "kotlinlang.org",
	"ruby-doc.org", "doc.rust-lang.org", "www.typescriptlang.org", "react.dev", "angular.io", "vuejs.org",
	"nextjs.org", "expressjs.com", "nodejs.org", "bun.sh", "jquery.com", "getbootstrap.com",
	"tailwindcss.com", "d3js.org", "threejs.org", "redux.js.org", "webpack.js.org", "jestjs.io",
	"reactrouter.com", "docs.djangoproject.com", "flask.palletsprojects.com", "fastapi.tiangolo.com",
	"pandas.pydata.org", "numpy.org", "www.tensorflow.org", "pytorch.org", "scikit-learn.org",
	"matplotlib.org", "requests.readthedocs.io", "jupyter.org", "laravel.com", "symfony.com",
	"wordpress.org/documentation", "docs.spring.io", "hibernate.org", "tomcat.apache.org", "gradle.org",
	"maven.apache.org", "asp.net", "dotnet.microsoft.com", "blazor.net", "reactnative.dev",
	"docs.flutter.dev", "developer.apple.com", "developer.android.com", "keras.io", "spark.apache.org",
	"huggingface.co/docs", "www.kaggle.com/docs", "www.mongodb.com", "redis.io", "www.postgresql.org",
	"dev.mysql.com", "www.sqlite.org", "graphql.org", "prisma.io", "docs.getdbt.com", "docs.aws.amazon.com",
	"cloud.google.com", "kubernetes.io", "www.docker.com", "www.terraform.io", "www.ansible.com",
	"vercel.com/docs", "docs.stripe.com", "docs.netlify.com", "devcenter.heroku.com", "dev.wix.com/docs",
	"cypress.io", "selenium.dev", "docs.unity.com", "docs.unrealengine.com", "git-scm.com", "nginx.org",
	"httpd.apache.org",
}

var (
	preapprovedHosts    = map[string]bool{}
	preapprovedPrefixes = map[string][]string{}
	// strictPathHosts take only the paths strictPath accepts below
	// their prefixes (Claude Code: github.com and
	// raw.githubusercontent.com, main branch only).
	strictPathHosts = map[string]bool{"github.com": true, "raw.githubusercontent.com": true}
	encodedSep      = regexp.MustCompile(`(?i)%(25)*(2f|5c|2e)`)
	rawMain         = regexp.MustCompile(`^/[^/]+/[^/]+/refs/heads/main/.`)
	githubMain      = regexp.MustCompile(`^/[^/]+/[^/]+(/?|/(tree|blob)/main(/.*)?)$`)
)

func init() {
	for _, e := range preapprovedEntries {
		host, path, ok := strings.Cut(e, "/")
		if !ok {
			preapprovedHosts[host] = true
			continue
		}
		preapprovedPrefixes[host] = append(preapprovedPrefixes[host], "/"+path)
	}
}

// PreapprovedHosts lists the preapproved entries ("host" or "host/path").
func PreapprovedHosts() []string { return append([]string(nil), preapprovedEntries...) }

// Preapproved reports whether host and path are on the preapproved list.
func Preapproved(host, path string) bool {
	if preapprovedHosts[host] {
		return true
	}
	prefixes := preapprovedPrefixes[host]
	if len(prefixes) == 0 || encodedSep.MatchString(path) {
		return false
	}
	for _, p := range prefixes {
		if path == p || strings.HasPrefix(path, p+"/") {
			if !strictPathHosts[host] || host+p == "github.com/anthropics" {
				return true
			}
			if host == "raw.githubusercontent.com" {
				return rawMain.MatchString(path)
			}
			return githubMain.MatchString(path)
		}
	}
	return false
}

// PreapprovedURL reports whether a URL is on the preapproved list.
func PreapprovedURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	return Preapproved(u.Hostname(), u.EscapedPath())
}

func stripWWW(h string) string { return strings.TrimPrefix(h, "www.") }

// PermittedRedirect reports whether a redirect from one URL to another
// is followed (Claude Code's rule): same scheme, same port, no
// credentials, and the same host give or take a leading "www."; a
// redirect may not leave a preapproved path for one that is not.
func PermittedRedirect(from, to string) bool {
	f, err := url.Parse(from)
	if err != nil {
		return false
	}
	t, err := url.Parse(to)
	if err != nil {
		return false
	}
	if t.Scheme != f.Scheme {
		return false
	}
	base := stripWWW(f.Hostname())
	for _, h := range []string{f.Hostname(), base, "www." + base} {
		if Preapproved(h, f.EscapedPath()) {
			ok := false
			for _, h2 := range []string{f.Hostname(), base, "www." + base} {
				ok = ok || Preapproved(h2, t.EscapedPath())
			}
			if !ok {
				return false
			}
			break
		}
	}
	if t.Port() != f.Port() || t.User != nil {
		return false
	}
	return stripWWW(t.Hostname()) == base
}
