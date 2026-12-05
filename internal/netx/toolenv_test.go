package netx

import (
	"strings"
	"testing"
)

// NET-SHELL-01: proxy variables of other tools derived for shell
// commands (Claude Code's shell environment), never overriding.
func TestToolProxyEnv(t *testing.T) {
	if got := ToolProxyEnv([]string{"PATH=/bin"}, nil); got != nil {
		t.Fatalf("no proxy: %v", got)
	}
	env := []string{
		"HTTPS_PROXY=http://u:p@corp.example:3128",
		"HTTP_PROXY=http://corp.example:8080",
		"NO_PROXY=.internal,10.0.0.0/8",
		"no_proxy=localhost",
		"npm_config_proxy=http://mine:1",
	}
	got := map[string]string{}
	for _, kv := range ToolProxyEnv(env, func(k string) (string, bool) {
		if k == "DOCKER_HTTP_PROXY" {
			return "keep", true
		}
		return "", false
	}) {
		k, v, _ := strings.Cut(kv, "=")
		got[k] = v
	}
	want := map[string]string{
		"YARN_HTTPS_PROXY":        "http://u:p@corp.example:3128",
		"npm_config_https_proxy":  "http://u:p@corp.example:3128",
		"npm_config_noproxy":      "localhost,.internal,10.0.0.0/8",
		"GLOBAL_AGENT_HTTP_PROXY": "http://corp.example:8080",
		"ELECTRON_GET_USE_PROXY":  "1",
		"DOCKER_HTTPS_PROXY":      "http://u:p@corp.example:3128",
		"CLOUDSDK_PROXY_ADDRESS":  "corp.example",
		"CLOUDSDK_PROXY_PORT":     "3128",
		"CLOUDSDK_PROXY_USERNAME": "u",
		"CLOUDSDK_PROXY_PASSWORD": "p",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if _, ok := got["npm_config_proxy"]; ok {
		t.Error("overrode npm_config_proxy")
	}
	if _, ok := got["DOCKER_HTTP_PROXY"]; ok {
		t.Error("overrode DOCKER_HTTP_PROXY from the daemon environment")
	}
	j := got["JAVA_TOOL_OPTIONS"]
	for _, s := range []string{"-Dhttps.proxyHost=corp.example", "-Dhttps.proxyPort=3128", "-Dhttp.proxyPort=8080", "-Dhttps.proxyUser=u", "-Dhttp.nonProxyHosts=localhost|*.internal|10.*", "-Djdk.http.auth.tunneling.disabledSchemes="} {
		if !strings.Contains(j, s) {
			t.Errorf("JAVA_TOOL_OPTIONS %q lacks %q", j, s)
		}
	}
	if h := javaNonProxyHosts("172.16.0.0/12,192.168.1.0/24"); h != "172.16.*|172.17.*|172.18.*|172.19.*|172.20.*|172.21.*|172.22.*|172.23.*|172.24.*|172.25.*|172.26.*|172.27.*|172.28.*|172.29.*|172.30.*|172.31.*|192.168.1.*" {
		t.Errorf("nonProxyHosts = %q", h)
	}
}
