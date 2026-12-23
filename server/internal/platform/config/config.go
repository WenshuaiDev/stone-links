package config

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type Config struct {
	Site, Cookie, Env, Origin, DSN, Redis, LogLevel                            string
	Proxy                                                                      *net.IPNet
	Digest                                                                     []byte
	Deny                                                                       []string
	Local                                                                      bool
	DBPool, RedisPool, HashConcurrency, IPLimit, FailureLimit                  int
	Request, Lock, Cache, Hash, Idle, Absolute, Token, IPWindow, FailureWindow time.Duration
}

func get(k, fallback string) string {
	if v, ok := os.LookupEnv(k); ok {
		return v
	}
	return fallback
}
func secret(name string) (string, error) {
	file := get(name+"_FILE", "/run/secrets/"+strings.ToLower(name))
	b, err := os.ReadFile(file)
	s := strings.TrimRight(string(b), "\r\n")
	if err != nil || strings.TrimSpace(s) == "" {
		return "", fmt.Errorf("missing %s secret", name)
	}
	return s, nil
}
func (c *Config) policy() error {
	for _, v := range []struct {
		name, def string
		out       *time.Duration
	}{
		{"API_TIMEOUT", "5s", &c.Request}, {"DB_LOCK_TIMEOUT", "2s", &c.Lock}, {"REDIS_TIMEOUT", "500ms", &c.Cache},
		{"HASH_WAIT", "1s", &c.Hash}, {"SESSION_IDLE", "30m", &c.Idle}, {"SESSION_ABSOLUTE", "8h", &c.Absolute},
		{"TOKEN_TTL", "30m", &c.Token}, {"IP_WINDOW", "1m", &c.IPWindow}, {"FAILURE_WINDOW", "15m", &c.FailureWindow},
	} {
		d, err := time.ParseDuration(get(v.name, v.def))
		if err != nil || d < time.Millisecond {
			return fmt.Errorf("invalid %s", v.name)
		}
		*v.out = d
	}
	if c.Idle > c.Absolute || c.Absolute > 8*time.Hour || c.Idle > 30*time.Minute || c.Token > 30*time.Minute ||
		c.Lock > 2*time.Second || c.Cache > 500*time.Millisecond || c.Lock >= c.Request {
		return errors.New("invalid timeout ordering or maximum")
	}
	for _, v := range []struct {
		name, def string
		out       *int
	}{
		{"DB_POOL", "25", &c.DBPool}, {"REDIS_POOL", "25", &c.RedisPool}, {"HASH_CONCURRENCY", "4", &c.HashConcurrency},
		{"IP_LIMIT", "30", &c.IPLimit}, {"FAILURE_LIMIT", "5", &c.FailureLimit},
	} {
		n, err := strconv.Atoi(get(v.name, v.def))
		if err != nil || n < 1 || n > 10000 {
			return fmt.Errorf("invalid %s", v.name)
		}
		*v.out = n
	}
	return nil
}

func Load() (Config, error) {
	c := Config{Env: os.Getenv("STONE_ENV"), Origin: os.Getenv("SITE_ORIGIN"), Redis: os.Getenv("REDIS_ADDR"), LogLevel: get("LOG_LEVEL", "info")}
	if !regexp.MustCompile("^[a-z][a-z0-9_-]{0,39}$").MatchString(c.Env) {
		return c, errors.New("invalid STONE_ENV")
	}
	c.Site = get("SITE_ID", "admin")
	c.Cookie = get("COOKIE_NAME", "__Host-admin_sid")
	if !regexp.MustCompile("^[a-z][a-z0-9_-]{0,39}$").MatchString(c.Site) || !regexp.MustCompile("^__Host-[A-Za-z0-9_-]{1,64}$").MatchString(c.Cookie) {
		return c, errors.New("invalid SITE_ID or COOKIE_NAME")
	}
	site, err := url.Parse(c.Origin)
	if err != nil || site.User != nil || site.Hostname() == "" || c.Origin != site.Scheme+"://"+site.Host {
		return c, errors.New("invalid SITE_ORIGIN")
	}
	if port := site.Port(); port != "" {
		n, e := strconv.Atoi(port)
		if e != nil || n < 1 || n > 65535 {
			return c, errors.New("invalid origin port")
		}
	}
	c.Local = get("LOCAL_HTTP", "false") == "true"
	if c.Local {
		if c.Env != "development" || site.Scheme != "http" || !(net.ParseIP(site.Hostname()).IsLoopback() || site.Hostname() == "localhost") {
			return c, errors.New("local HTTP requires development loopback")
		}
	} else if site.Scheme != "https" || os.Getenv("TRUSTED_PROXY") == "" || get("LOCAL_HTTP", "false") != "false" {
		return c, errors.New("HTTPS and trusted TLS proxy required")
	}
	if cidr := os.Getenv("TRUSTED_PROXY"); cidr != "" {
		_, c.Proxy, err = net.ParseCIDR(cidr)
		if err != nil {
			return c, errors.New("invalid TRUSTED_PROXY")
		}
		if mask, _ := c.Proxy.Mask.Size(); mask == 0 {
			return c, errors.New("wildcard proxy not allowed")
		}
	}
	if c.LogLevel != "info" && c.LogLevel != "warn" && c.LogLevel != "error" {
		return c, errors.New("invalid LOG_LEVEL")
	}
	if err := c.policy(); err != nil {
		return c, err
	}
	if _, _, err := net.SplitHostPort(c.Redis); err != nil {
		return c, errors.New("invalid REDIS_ADDR")
	}
	if c.DSN, err = secret("DATABASE_URL"); err != nil {
		return c, err
	}
	u, err := url.Parse(c.DSN)
	if err != nil || u.Scheme != "postgres" || u.Host == "" || u.User == nil {
		return c, errors.New("invalid database URL")
	}
	key, err := secret("DIGEST_KEY")
	if err != nil || len(key) < 32 {
		return c, errors.New("missing or short DIGEST_KEY")
	}
	c.Digest = []byte(key)
	b, err := os.ReadFile(get("DENY_LIST", "/etc/stone/password-deny-v1.txt"))
	if err != nil {
		return c, errors.New("missing DENY_LIST")
	}
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "#") {
			c.Deny = append(c.Deny, strings.TrimSuffix(line, "\r"))
		}
	}
	if len(c.Deny) == 0 {
		return c, errors.New("empty DENY_LIST")
	}
	return c, nil
}
