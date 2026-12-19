package scan

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Scanner names.
const (
	Grype = "grype"
	Trivy = "trivy"
)

// Parsed is the normalized content of one scanner report.
type Parsed struct {
	Findings       []Finding
	ScannerVersion string
	DBVersion      string // vulnerability DB build time or schema, if reported
	ImageDigest    string // repo digest or image ID of the scanned image, if reported
}

const (
	maxTitle    = 200
	maxLocation = 500
)

// --- Grype (grype -o json) ---------------------------------------------

type grypeVuln struct {
	ID          string   `json:"id"`
	DataSource  string   `json:"dataSource"`
	Severity    string   `json:"severity"`
	URLs        []string `json:"urls"`
	Description string   `json:"description"`
	Fix         struct {
		Versions []string `json:"versions"`
		State    string   `json:"state"`
	} `json:"fix"`
}

type grypeReport struct {
	Matches []struct {
		Vulnerability          grypeVuln   `json:"vulnerability"`
		RelatedVulnerabilities []grypeVuln `json:"relatedVulnerabilities"`
		Artifact               struct {
			Name      string `json:"name"`
			Version   string `json:"version"`
			Type      string `json:"type"`
			Locations []struct {
				Path string `json:"path"`
			} `json:"locations"`
		} `json:"artifact"`
	} `json:"matches"`
	Source *struct {
		Type   string          `json:"type"`
		Target json.RawMessage `json:"target"`
	} `json:"source"`
	Descriptor *struct {
		Name    string          `json:"name"`
		Version string          `json:"version"`
		DB      json.RawMessage `json:"db"`
	} `json:"descriptor"`
}

// ParseGrype parses the JSON output of "grype -o json".
func ParseGrype(data []byte) (Parsed, error) {
	var r grypeReport
	if err := json.Unmarshal(data, &r); err != nil {
		return Parsed{}, fmt.Errorf("grype report: %w", err)
	}
	if r.Matches == nil && r.Descriptor == nil {
		return Parsed{}, errors.New("grype report: no matches or descriptor; not a grype JSON report")
	}
	var p Parsed
	for _, m := range r.Matches {
		v := m.Vulnerability
		sev := ParseSeverity(v.Severity)
		desc := v.Description
		// Grype often reports GHSA/distro entries with the NVD record as a
		// related vulnerability; use it to fill gaps.
		for _, rel := range m.RelatedVulnerabilities {
			if sev == SeverityUnknown {
				sev = ParseSeverity(rel.Severity)
			}
			if desc == "" {
				desc = rel.Description
			}
		}
		fixed := ""
		if strings.EqualFold(v.Fix.State, "fixed") {
			fixed = strings.Join(v.Fix.Versions, ", ")
		}
		url := v.DataSource
		if url == "" && len(v.URLs) > 0 {
			url = v.URLs[0]
		}
		// OS packages point to the package database (/var/lib/dpkg/status), which
		// tells nothing; language packages to their binary or lock file.
		var loc string
		if !isOSPackage(m.Artifact.Type) {
			for _, l := range m.Artifact.Locations {
				loc = mergeVersions(loc, l.Path)
			}
		}
		p.Findings = append(p.Findings, Finding{
			VulnID:           v.ID,
			PkgName:          m.Artifact.Name,
			PkgType:          m.Artifact.Type,
			InstalledVersion: m.Artifact.Version,
			FixedVersion:     fixed,
			Severity:         sev,
			Title:            firstLine(desc, maxTitle),
			URL:              url,
			Scanner:          Grype,
			Location:         firstLine(loc, maxLocation),
		})
	}
	p.Findings = Dedupe(p.Findings)
	if r.Descriptor != nil {
		p.ScannerVersion = r.Descriptor.Version
		p.DBVersion = grypeDBVersion(r.Descriptor.DB)
	}
	if r.Source != nil {
		var t struct {
			ImageID        string   `json:"imageID"`
			ManifestDigest string   `json:"manifestDigest"`
			RepoDigests    []string `json:"repoDigests"`
		}
		if json.Unmarshal(r.Source.Target, &t) == nil {
			switch {
			case len(t.RepoDigests) > 0:
				p.ImageDigest = t.RepoDigests[0]
			case t.ImageID != "":
				p.ImageDigest = t.ImageID
			}
		}
	}
	return p, nil
}

// grypeDBVersion reads the DB build time from the descriptor. Older grype
// versions report {"built": …, "schemaVersion": 5}, newer ones
// {"status": {"built": …, "schemaVersion": "v6.0.2"}}.
func grypeDBVersion(raw json.RawMessage) string {
	type status struct {
		Built         string          `json:"built"`
		SchemaVersion json.RawMessage `json:"schemaVersion"`
	}
	var db struct {
		status
		Status *status `json:"status"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &db) != nil {
		return ""
	}
	s := db.status
	if db.Status != nil {
		s = *db.Status
	}
	schema := strings.Trim(string(s.SchemaVersion), `"`)
	switch {
	case s.Built != "" && schema != "":
		return s.Built + " (schema " + schema + ")"
	case s.Built != "":
		return s.Built
	default:
		return schema
	}
}

// --- Trivy (trivy image --format json) ---------------------------------

type trivyReport struct {
	SchemaVersion int    `json:"SchemaVersion"`
	ArtifactName  string `json:"ArtifactName"`
	Trivy         *struct {
		Version string `json:"Version"`
	} `json:"Trivy"`
	Metadata struct {
		ImageID     string   `json:"ImageID"`
		RepoDigests []string `json:"RepoDigests"`
	} `json:"Metadata"`
	Results []struct {
		Target          string `json:"Target"`
		Class           string `json:"Class"`
		Type            string `json:"Type"`
		Vulnerabilities []struct {
			VulnerabilityID  string `json:"VulnerabilityID"`
			PkgName          string `json:"PkgName"`
			InstalledVersion string `json:"InstalledVersion"`
			FixedVersion     string `json:"FixedVersion"`
			Severity         string `json:"Severity"`
			Title            string `json:"Title"`
			Description      string `json:"Description"`
			PrimaryURL       string `json:"PrimaryURL"`
		} `json:"Vulnerabilities"`
	} `json:"Results"`
}

// ParseTrivy parses the JSON output of "trivy image --format json".
func ParseTrivy(data []byte) (Parsed, error) {
	var r trivyReport
	if err := json.Unmarshal(data, &r); err != nil {
		return Parsed{}, fmt.Errorf("trivy report: %w", err)
	}
	if r.SchemaVersion == 0 {
		return Parsed{}, errors.New("trivy report: SchemaVersion missing; not a trivy JSON report")
	}
	var p Parsed
	for _, res := range r.Results {
		// Language packages (Go binaries, lock files) name their file as target;
		// OS packages name the image ("image (debian 12.13)").
		loc := ""
		if res.Class == "lang-pkgs" && res.Target != "" {
			loc = "/" + strings.TrimPrefix(res.Target, "/")
		}
		for _, v := range res.Vulnerabilities {
			t := v.Title
			if t == "" {
				t = v.Description
			}
			p.Findings = append(p.Findings, Finding{
				VulnID:           v.VulnerabilityID,
				PkgName:          v.PkgName,
				PkgType:          res.Type,
				InstalledVersion: v.InstalledVersion,
				FixedVersion:     mergeVersions(v.FixedVersion, ""),
				Severity:         ParseSeverity(v.Severity),
				Title:            firstLine(t, maxTitle),
				URL:              v.PrimaryURL,
				Scanner:          Trivy,
				Location:         firstLine(loc, maxLocation),
			})
		}
	}
	p.Findings = Dedupe(p.Findings)
	if r.Trivy != nil {
		p.ScannerVersion = r.Trivy.Version
	}
	switch {
	case len(r.Metadata.RepoDigests) > 0:
		p.ImageDigest = r.Metadata.RepoDigests[0]
	case r.Metadata.ImageID != "":
		p.ImageDigest = r.Metadata.ImageID
	}
	return p, nil
}

// Parse dispatches to the parser of a scanner.
func Parse(scanner string, data []byte) (Parsed, error) {
	switch scanner {
	case Grype:
		return ParseGrype(data)
	case Trivy:
		return ParseTrivy(data)
	}
	return Parsed{}, fmt.Errorf("unknown scanner %q", scanner)
}
