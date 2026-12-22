package config

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
)

const (
	CRMCSV              = "csv"
	CRMBitrix24         = "bitrix24"
	SiteCSV             = "csv"
	SitePostgres        = "postgres"
	TransportDirect     = "direct"
	TransportProduction = "production-direct"
)

type Config struct {
	CorrectionEnabled  bool
	CRMSource          string
	Bitrix24WebhookURL string
	SiteSource         string
	DBTransport        string
	SiteDB             DBConfig
	DB                 DBConfig
	Server             ServerConfig
	CSV                CSVConfig
}

type DBConfig struct {
	Host     string
	Port     string
	User     string
	Password string
	Name     string
	SSLMode  string
}

type ServerConfig struct {
	Addr string
}

type CSVConfig struct {
	CRMPath  string
	SitePath string
}

type envReader struct {
	errs []error
}

func (r *envReader) required(key string) string {
	v := os.Getenv(key)
	if v == "" {
		r.errs = append(r.errs, fmt.Errorf("%s is required", key))
	}
	return v
}

func (r *envReader) optional(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func Load() (Config, error) {
	r := &envReader{}
	source := r.optional("SITE_SOURCE", SiteCSV)

	cfg := Config{
		CRMSource:   r.optional("CRM_SOURCE", CRMCSV),
		SiteSource:  source,
		DBTransport: r.optional("DB_TRANSPORT", TransportDirect),
		Server:      ServerConfig{Addr: ":" + r.optional("PORT", "8080")},
	}
	if raw, present := os.LookupEnv("CORRECTION_ENABLED"); present {
		switch raw {
		case "true":
			cfg.CorrectionEnabled = true
		case "false":
		default:
			r.errs = append(r.errs, errors.New("CORRECTION_ENABLED must be true or false"))
		}
	}
	switch cfg.CRMSource {
	case CRMCSV:
		cfg.CSV.CRMPath = r.required("CRM_PATH")
	case CRMBitrix24:
		cfg.Bitrix24WebhookURL = r.required("WEBHOOK_URL")
		if cfg.Bitrix24WebhookURL != "" {
			if err := ValidateBitrix24WebhookURL(cfg.Bitrix24WebhookURL); err != nil {
				r.errs = append(r.errs, err)
			}
		}
	default:
		r.errs = append(r.errs, errors.New("CRM_SOURCE must be csv or bitrix24"))
	}
	if source != SiteCSV && source != SitePostgres {
		r.errs = append(r.errs, errors.New("SITE_SOURCE must be csv or postgres"))
	}
	switch cfg.DBTransport {
	case TransportDirect:
		cfg.DB = r.database("DB_")
		cfg.DB.SSLMode = r.optional("DB_SSLMODE", "prefer")
		switch source {
		case SiteCSV:
			cfg.CSV.SitePath = r.required("SITE_PATH")
		case SitePostgres:
			cfg.SiteDB = r.database("SITE_DB_")
			cfg.SiteDB.SSLMode = r.required("SITE_DB_SSLMODE")
		}
	case TransportProduction:
		cfg.Server.Addr = "127.0.0.1:8080"
		if cfg.CRMSource != CRMBitrix24 {
			r.errs = append(r.errs, errors.New("DB_TRANSPORT=production-direct requires CRM_SOURCE=bitrix24"))
		}
		if source != SitePostgres {
			r.errs = append(r.errs, errors.New("DB_TRANSPORT=production-direct requires SITE_SOURCE=postgres"))
		}
		cfg.SiteDB = r.productionDatabase("SITE_")
		cfg.DB = r.productionDatabase("OD_")
	default:
		r.errs = append(r.errs, errors.New("DB_TRANSPORT must be direct or production-direct"))
	}
	if err := errors.Join(r.errs...); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func ValidateBitrix24WebhookURL(raw string) error {
	invalid := errors.New("WEBHOOK_URL must be a classic HTTPS webhook or an HTTP loopback IP URL with path /")
	u, err := url.Parse(raw)
	if err != nil || !validHost(u.Hostname()) || strings.HasSuffix(u.Host, ":") || (u.Port() != "" && !validPort(u.Port())) || u.User != nil ||
		strings.ContainsAny(raw, "%?#\\") {
		return invalid
	}
	if u.Scheme == "http" {
		ip, err := netip.ParseAddr(u.Hostname())
		if err == nil && ip.IsLoopback() && u.Path == "/" {
			return nil
		}
		return invalid
	}
	if u.Scheme != "https" {
		return invalid
	}
	parts := strings.Split(u.Path, "/")
	if len(parts) != 5 || parts[0] != "" || parts[1] != "rest" || parts[4] != "" {
		return invalid
	}
	id, err := strconv.ParseUint(parts[2], 10, 64)
	if err != nil || id == 0 || parts[3] == "" || parts[3] == "." || parts[3] == ".." || u.EscapedPath() != u.Path {
		return invalid
	}
	return nil
}

func (r *envReader) database(prefix string) DBConfig {
	cfg := DBConfig{
		Host: r.required(prefix + "HOST"), Name: r.required(prefix + "NAME"),
		User: r.required(prefix + "USER"), Password: r.required(prefix + "PASSWORD"),
	}
	cfg.Port = r.required(prefix + "PORT")
	return cfg
}

func (r *envReader) productionDatabase(prefix string) DBConfig {
	cfg := r.database(prefix)
	cfg.SSLMode = "disable"
	if cfg.Host != "" && !validHost(cfg.Host) {
		r.errs = append(r.errs, fmt.Errorf("%sHOST must be a DNS name or IP address", prefix))
	}
	if cfg.Port != "" && !validPort(cfg.Port) {
		r.errs = append(r.errs, fmt.Errorf("%sPORT must be a decimal port from 1 to 65535", prefix))
	}
	return cfg
}

func validHost(host string) bool {
	if addr, err := netip.ParseAddr(host); err == nil {
		return addr.Zone() == ""
	}
	host = strings.TrimSuffix(host, ".")
	if len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || ch == '-') {
				return false
			}
		}
	}
	return true
}

func validPort(raw string) bool {
	port, err := strconv.ParseUint(raw, 10, 16)
	return err == nil && port > 0
}
