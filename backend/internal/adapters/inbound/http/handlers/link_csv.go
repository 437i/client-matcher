package handlers

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"

	"github.com/437i/client-matcher/backend/internal/application/services"
)

var linkCSVHeader = []string{"site_id", "site_full_name", "site_birthday", "crm_id", "crm_full_name", "crm_birthday"}

func writeLinksCSV(w io.Writer, rows []services.ExportRow) error {
	if _, err := w.Write([]byte("\ufeff")); err != nil {
		return fmt.Errorf("write csv BOM: %w", err)
	}

	cw := csv.NewWriter(w)

	if err := cw.Write(linkCSVHeader); err != nil {
		return fmt.Errorf("write csv header: %w", err)
	}

	for _, row := range rows {
		var siteName, siteBirthday, crmName, crmBirthday string
		if row.Site != nil {
			siteName = siteClientFullName(*row.Site)
			if row.Site.Birthday != nil {
				siteBirthday = row.Site.Birthday.String()
			}
		}
		if row.CRM != nil {
			crmName = row.CRM.FullName()
			if row.CRM.Birthday != nil {
				crmBirthday = row.CRM.Birthday.String()
			}
		}
		rec := []string{strconv.FormatInt(row.SiteID, 10), escapeCSVName(siteName), siteBirthday, row.CRMID, escapeCSVName(crmName), crmBirthday}
		if err := cw.Write(rec); err != nil {
			return fmt.Errorf("write csv record: %w", err)
		}
	}

	cw.Flush()
	if err := cw.Error(); err != nil {
		return fmt.Errorf("flush csv: %w", err)
	}
	return nil
}

func escapeCSVName(name string) string {
	if name != "" {
		switch name[0] {
		case '=', '+', '-', '@', '\t', '\r':
			return "'" + name
		}
	}
	return name
}
