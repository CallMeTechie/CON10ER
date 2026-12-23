package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/callmetechie/con10er/internal/api"
	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/scan"
	"github.com/callmetechie/con10er/internal/store"
	"github.com/callmetechie/con10er/internal/version"
)

// maxExportFindings caps one export; real scans stay far below.
const maxExportFindings = 50000

// scanExportFilter is the selection of an export (like GET /scans/{scanId}).
type scanExportFilter struct {
	severity string
	fixable  bool
	q        string
}

func (f scanExportFilter) active() bool { return f.severity != "" || f.fixable || f.q != "" }

// describe names the selection in words for the Markdown header.
func (f scanExportFilter) describe(lang string) string {
	var parts []string
	en := lang == "en"
	if f.severity != "" {
		label := scan.SeverityLabel(scan.Severity(f.severity), lang)
		if en {
			parts = append(parts, "at least "+strings.ToLower(label))
		} else {
			parts = append(parts, "mindestens "+strings.ToLower(label))
		}
	}
	if f.fixable {
		if en {
			parts = append(parts, "only fixable")
		} else {
			parts = append(parts, "nur behebbare")
		}
	}
	if f.q != "" {
		if en {
			parts = append(parts, fmt.Sprintf("search %q", f.q))
		} else {
			parts = append(parts, fmt.Sprintf("Suche „%s“", f.q))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	if en {
		return "filtered: " + strings.Join(parts, ", ")
	}
	return "gefiltert: " + strings.Join(parts, ", ")
}

// scanExportData is everything an export needs.
type scanExportData struct {
	run      store.ScanRun
	envName  string
	findings []scan.Finding
	meta     scan.ExportMeta
	assess   *api.AssessmentExport
}

// loadScanExport loads a scan with its (filtered) findings for an export;
// the caller needs perm for the scan's environment.
func (h *handlers) loadScanExport(ctx context.Context, perm, id string, f scanExportFilter, lang string) (scanExportData, error) {
	r, err := h.loadScan(ctx, perm, id)
	if err != nil {
		return scanExportData{}, err
	}
	if r.Status == store.ScanRunning {
		return scanExportData{}, errStatus(http.StatusConflict, "busy", "Der Scan läuft noch; der Export ist möglich, sobald er fertig ist")
	}
	ff := store.FindingFilter{FixableOnly: f.fixable, Search: f.q, Limit: maxExportFindings}
	if f.severity != "" {
		ff.MinSeverityRank = scan.Severity(f.severity).Rank()
	}
	list, _, err := h.opts.Store.ListVulnerabilities(ctx, r.ID, ff)
	if err != nil {
		return scanExportData{}, err
	}
	d := scanExportData{run: r, findings: make([]scan.Finding, 0, len(list))}
	for _, v := range list {
		d.findings = append(d.findings, scan.Finding{VulnID: v.VulnID, PkgName: v.PkgName, PkgType: v.PkgType,
			InstalledVersion: v.InstalledVersion, FixedVersion: v.FixedVersion, Severity: scan.Severity(v.Severity), Title: v.Title,
			URL: v.URL, Scanner: r.Scanner, Location: v.Location})
	}
	if e, err := h.opts.Store.GetEnvironment(ctx, r.EnvironmentID); err == nil {
		d.envName = e.Name
	}
	var sum scan.Summary
	_ = json.Unmarshal([]byte(r.Summary), &sum)
	d.meta = scan.ExportMeta{ScanID: r.ID, Image: r.ImageRef, ImageID: r.ImageID, ImageDigest: r.ImageDigest, Host: d.envName,
		Scanner: r.Scanner, ScannerVersion: r.ScannerVersion, ScannerImage: r.ScannerImage, DBVersion: r.DBVersion, StartedAt: r.StartedAt,
		Summary: sum, Filter: f.describe(lang), Generator: "CON10ER " + version.Version, GeneratedAt: time.Now().UTC(), Lang: lang}
	a := h.scanAssessmentFor(ctx, r, lang)
	d.assess, d.meta.Assessment = assessmentExport(a), assessmentMarkdown(a, lang)
	return d, nil
}

func (h *handlers) ExportScan(ctx context.Context, req api.ExportScanRequestObject) (api.ExportScanResponseObject, error) {
	format := "md"
	if req.Params.Format != nil {
		format = string(*req.Params.Format)
	}
	lang := "de"
	if req.Params.Lang != nil && *req.Params.Lang == api.ExportScanParamsLangEn {
		lang = "en"
	}
	f := scanExportFilter{fixable: deref(req.Params.Fixable), q: strings.TrimSpace(deref(req.Params.Q))}
	if req.Params.Severity != nil {
		f.severity = string(*req.Params.Severity)
	}
	switch format {
	case "md", "json", "csv", "sarif":
	default:
		return nil, badRequest("format: md, json, csv oder sarif")
	}
	d, err := h.loadScanExport(ctx, auth.PermScanRead, req.ScanId, f, lang)
	if err != nil {
		return nil, err
	}
	ext := map[string]string{"md": "md", "json": "json", "csv": "csv", "sarif": "sarif"}[format]
	name := scan.ExportFilename(d.run.ImageRef, d.run.StartedAt, ext)
	headers := api.ExportScan200ResponseHeaders{ContentDisposition: ptr(attachmentHeader(name))}
	h.audit(ctx, auditEntry{Action: "scan.export", ResourceType: "scan", ResourceID: d.run.ID, ResourceName: d.run.ImageRef,
		EnvironmentID: d.run.EnvironmentID, Outcome: outcomeSuccess,
		Details: map[string]any{"format": format, "filtered": f.active(), "findings": len(d.findings)}})
	switch format {
	case "json":
		return api.ExportScan200JSONResponse{Body: h.scanExportJSON(d, f, lang), Headers: headers}, nil
	case "csv":
		b := scan.ExportCSV(d.meta, d.findings)
		return api.ExportScan200TextcsvResponse{Body: bytes.NewReader(b), ContentLength: int64(len(b)), Headers: headers}, nil
	case "sarif":
		b, err := scan.ExportSARIF(d.meta, d.findings)
		if err != nil {
			return nil, err
		}
		var body map[string]any
		if err := json.Unmarshal(b, &body); err != nil {
			return nil, err
		}
		return api.ExportScan200ApplicationSarifPlusJSONResponse{Body: body, Headers: headers}, nil
	}
	b := scan.ExportMarkdown(d.meta, d.findings)
	return api.ExportScan200TextmarkdownResponse{Body: bytes.NewReader(b), ContentLength: int64(len(b)), Headers: headers}, nil
}

// scanExportJSON builds the machine-readable export (schema ScanExport).
func (h *handlers) scanExportJSON(d scanExportData, f scanExportFilter, lang string) api.ScanExport {
	out := api.ScanExport{SchemaVersion: scan.ExportSchemaVersion, GeneratedAt: d.meta.GeneratedAt, Scan: toAPIScan(d.run),
		EnvironmentName: nonEmpty(d.envName), Assessment: d.assess, Findings: make([]api.Vulnerability, 0, len(d.findings)),
		Remediation: []api.ScanRemediation{}, Filter: api.ScanExportFilter{Filtered: f.active(), Fixable: nil, Q: nonEmpty(f.q)}}
	out.Generator.Name, out.Generator.Version = "CON10ER", version.Version
	if f.fixable {
		out.Filter.Fixable = ptr(true)
	}
	if f.severity != "" {
		out.Filter.Severity = ptr(api.VulnerabilitySeverity(f.severity))
	}
	for _, v := range d.findings {
		out.Findings = append(out.Findings, toAPIVulnerability(v))
	}
	for _, r := range scan.Remediations(d.findings, lang) {
		out.Remediation = append(out.Remediation, api.ScanRemediation{PkgName: r.PkgName, PkgType: r.PkgType,
			InstalledVersion: r.InstalledVersion, Location: nonEmpty(r.Location), FixedVersion: nonEmpty(r.FixedVersion),
			Severity: api.VulnerabilitySeverity(r.Severity), VulnIds: r.VulnIDs, Hint: r.Hint, Command: nonEmpty(r.Command)})
	}
	return out
}

// toAPIVulnerability converts a finding for the API.
func toAPIVulnerability(v scan.Finding) api.Vulnerability {
	return api.Vulnerability{VulnId: v.VulnID, PkgName: v.PkgName, PkgType: v.PkgType, InstalledVersion: v.InstalledVersion,
		FixedVersion: nonEmpty(v.FixedVersion), Severity: api.VulnerabilitySeverity(v.Severity), Title: nonEmpty(v.Title),
		Url: nonEmpty(v.URL), Location: nonEmpty(v.Location)}
}

// scanReportArgs are the arguments of the assistant tool export_scan_report.
type scanReportArgs struct {
	ScanID   string `json:"scanId"`
	Severity string `json:"severity,omitempty"`
	Fixable  *bool  `json:"fixable,omitempty"`
	Lang     string `json:"lang,omitempty"`
}

// attachmentFileName reads the plain file name of a Content-Disposition header.
func attachmentFileName(h string) string {
	_, rest, ok := strings.Cut(h, `filename="`)
	if !ok {
		return ""
	}
	name, _, _ := strings.Cut(rest, `"`)
	return name
}
