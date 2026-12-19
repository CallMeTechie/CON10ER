package scanmods

import (
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// SBOM and licences: Trivy (pinned like the vulnerability scanner) lists
// the packages of an image as CycloneDX; CON10ER keeps name, version, type,
// purl and licences per package and writes its own SPDX 2.3 and CycloneDX
// 1.6 documents from that, so both exports describe the same data.

// License classes.
const (
	LicenseOK     = "ok"
	LicenseReview = "review"
	LicenseNone   = "none"
)

// License families of the overview, in display order.
const (
	FamilyMIT    = "MIT"
	FamilyGPL    = "GPL-2.0 / 3.0"
	FamilyApache = "Apache-2.0"
	FamilyBSD    = "BSD"
	FamilyLGPL   = "LGPL"
	FamilyOther  = "Sonstige frei"
	FamilyNone   = "Ohne Lizenzangabe"
	FamilyReview = "Prüfen"
)

// Families lists the families in display order.
var Families = []string{FamilyMIT, FamilyGPL, FamilyApache, FamilyBSD, FamilyLGPL, FamilyOther, FamilyNone, FamilyReview}

// Package is a package of an SBOM.
type Package struct {
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	Type     string   `json:"type"`
	PURL     string   `json:"purl,omitempty"`
	Licenses []string `json:"licenses"`
	Image    string   `json:"image"`
}

// LicenseJoin is the separator of licences in storage and display.
const LicenseJoin = " / "

var reviewLicense = regexp.MustCompile(`(?i)(AGPL|SSPL|RSAL|Redis Source Available|BUSL|Business Source|Elastic-2\.0|Elastic License|Commons[- ]Clause|CC-BY-NC|Confluent Community|PolyForm)`)

// ClassifyLicenses returns the class and family of a package.
func ClassifyLicenses(ls []string) (class, family string) {
	if len(ls) == 0 {
		return LicenseNone, FamilyNone
	}
	for _, l := range ls {
		if reviewLicense.MatchString(l) {
			return LicenseReview, FamilyReview
		}
	}
	l := strings.ToUpper(ls[0])
	switch {
	case strings.HasPrefix(l, "MIT"):
		return LicenseOK, FamilyMIT
	case strings.HasPrefix(l, "LGPL"):
		return LicenseOK, FamilyLGPL
	case strings.HasPrefix(l, "GPL"):
		return LicenseOK, FamilyGPL
	case strings.HasPrefix(l, "APACHE"):
		return LicenseOK, FamilyApache
	case strings.HasPrefix(l, "BSD"):
		return LicenseOK, FamilyBSD
	}
	return LicenseOK, FamilyOther
}

// LicenseHint explains a licence that needs a look (no legal advice).
func LicenseHint(l string) string {
	u := strings.ToUpper(l)
	switch {
	case strings.Contains(u, "AGPL"):
		return "Unverändert genutzt: kein Handlungsbedarf. Bietest du eine veränderte Fassung Dritten über das Netz an, musst du deren Quelltext bereitstellen."
	case strings.Contains(u, "SSPL") || strings.Contains(u, "RSAL") || strings.Contains(u, "REDIS SOURCE"):
		return "Keine Open-Source-Lizenz. Für den Betrieb im eigenen Stack meist unkritisch – nicht als Dienst an Dritte weiterverkaufen."
	case strings.Contains(u, "BUSL") || strings.Contains(u, "BUSINESS SOURCE"):
		return "Quelltext verfügbar, aber mit Nutzungsgrenzen bis zum Wechsel auf eine freie Lizenz. Bedingungen des Herstellers lesen."
	case strings.Contains(u, "ELASTIC"):
		return "Keine Open-Source-Lizenz: nicht als verwalteten Dienst anbieten und Lizenzprüfungen nicht umgehen."
	case strings.Contains(u, "NC"):
		return "Nur nicht-kommerzielle Nutzung erlaubt."
	}
	return "Lizenz mit besonderen Bedingungen – bitte prüfen."
}

// TrivySBOMArgs are the arguments of the Trivy SBOM run of an image.
func TrivySBOMArgs(image string) []string {
	return []string{"image", "--format", "cyclonedx", "--quiet", "--image-src", "docker", "--cache-dir", "/cache", image}
}

// ParseCycloneDX reads the packages of a CycloneDX document (Trivy output).
func ParseCycloneDX(image string, data []byte) (pkgs []Package, tool string, err error) {
	var doc struct {
		Metadata struct {
			Tools struct {
				Components []struct {
					Name    string `json:"name"`
					Version string `json:"version"`
				} `json:"components"`
			} `json:"tools"`
		} `json:"metadata"`
		Components []struct {
			Type     string `json:"type"`
			Name     string `json:"name"`
			Group    string `json:"group"`
			Version  string `json:"version"`
			PURL     string `json:"purl"`
			Licenses []struct {
				License *struct {
					ID   string `json:"id"`
					Name string `json:"name"`
				} `json:"license"`
				Expression string `json:"expression"`
			} `json:"licenses"`
			Properties []struct {
				Name  string `json:"name"`
				Value string `json:"value"`
			} `json:"properties"`
		} `json:"components"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, "", fmt.Errorf("cyclonedx: %w", err)
	}
	for _, t := range doc.Metadata.Tools.Components {
		if t.Name != "" {
			tool = t.Name + " " + t.Version
			break
		}
	}
	for _, c := range doc.Components {
		if c.Type != "library" && c.Type != "application" && c.Type != "framework" {
			continue
		}
		p := Package{Name: c.Name, Version: c.Version, PURL: c.PURL, Image: image, Licenses: []string{}}
		if c.Group != "" && !strings.Contains(c.Name, "/") {
			p.Name = c.Group + "/" + c.Name
		}
		for _, pr := range c.Properties {
			if pr.Name == "aquasecurity:trivy:PkgType" {
				p.Type = pr.Value
			}
		}
		if p.Type == "" {
			p.Type = purlType(c.PURL)
		}
		for _, l := range c.Licenses {
			switch {
			case l.License != nil && l.License.ID != "":
				p.Licenses = appendUnique(p.Licenses, l.License.ID)
			case l.License != nil && l.License.Name != "":
				p.Licenses = appendUnique(p.Licenses, l.License.Name)
			case l.Expression != "":
				p.Licenses = appendUnique(p.Licenses, l.Expression)
			}
		}
		pkgs = append(pkgs, p)
	}
	SortPackages(pkgs)
	return pkgs, tool, nil
}

func appendUnique(l []string, s string) []string {
	if slices.Contains(l, s) {
		return l
	}
	return append(l, s)
}

func purlType(purl string) string {
	t, _, ok := strings.Cut(strings.TrimPrefix(purl, "pkg:"), "/")
	if !ok {
		return ""
	}
	return t
}

// SortPackages orders packages by name, version and image.
func SortPackages(p []Package) {
	slices.SortFunc(p, func(a, b Package) int {
		return cmp.Or(strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), strings.Compare(a.Version, b.Version),
			strings.Compare(a.Image, b.Image))
	})
}

// SplitLicenses splits stored licences.
func SplitLicenses(s string) []string {
	if strings.TrimSpace(s) == "" {
		return []string{}
	}
	return strings.Split(s, LicenseJoin)
}

// DocumentInfo names an SBOM document.
type DocumentInfo struct {
	Name      string // e.g. the stack or image
	Namespace string // unique URI of the document
	Tool      string // CON10ER version
	Created   time.Time
	SerialID  string // UUID of the CycloneDX document
}

var spdxIDChars = regexp.MustCompile(`[^A-Za-z0-9.-]+`)
var spdxLicenseID = regexp.MustCompile(`^[A-Za-z0-9.+-]+$`)

// SPDX writes an SPDX 2.3 JSON document.
func SPDX(info DocumentInfo, pkgs []Package) ([]byte, error) {
	type ref struct {
		Category string `json:"referenceCategory"`
		Type     string `json:"referenceType"`
		Locator  string `json:"referenceLocator"`
	}
	type pkg struct {
		Name             string `json:"name"`
		SPDXID           string `json:"SPDXID"`
		VersionInfo      string `json:"versionInfo,omitempty"`
		DownloadLocation string `json:"downloadLocation"`
		FilesAnalyzed    bool   `json:"filesAnalyzed"`
		LicenseConcluded string `json:"licenseConcluded"`
		LicenseDeclared  string `json:"licenseDeclared"`
		CopyrightText    string `json:"copyrightText"`
		ExternalRefs     []ref  `json:"externalRefs,omitempty"`
		Comment          string `json:"comment,omitempty"`
		PrimaryPurpose   string `json:"primaryPackagePurpose,omitempty"`
	}
	type rel struct {
		Element string `json:"spdxElementId"`
		Type    string `json:"relationshipType"`
		Related string `json:"relatedSpdxElement"`
	}
	type extracted struct {
		ID   string `json:"licenseId"`
		Text string `json:"extractedText"`
		Name string `json:"name"`
	}
	doc := map[string]any{
		"spdxVersion": "SPDX-2.3", "dataLicense": "CC0-1.0", "SPDXID": "SPDXRef-DOCUMENT", "name": info.Name,
		"documentNamespace": info.Namespace,
		"creationInfo": map[string]any{"created": info.Created.UTC().Format(time.RFC3339),
			"creators": []string{"Tool: " + info.Tool}},
	}
	var (
		packages  []pkg
		rels      []rel
		extra     []extracted
		seenExtra = map[string]bool{}
		images    = map[string]string{}
	)
	for _, p := range pkgs {
		if _, ok := images[p.Image]; !ok && p.Image != "" {
			id := fmt.Sprintf("SPDXRef-Image-%d", len(images)+1)
			images[p.Image] = id
			packages = append(packages, pkg{Name: p.Image, SPDXID: id, DownloadLocation: "NOASSERTION", LicenseConcluded: "NOASSERTION",
				LicenseDeclared: "NOASSERTION", CopyrightText: "NOASSERTION", PrimaryPurpose: "CONTAINER"})
			rels = append(rels, rel{"SPDXRef-DOCUMENT", "DESCRIBES", id})
		}
	}
	for i, p := range pkgs {
		id := fmt.Sprintf("SPDXRef-Package-%d-%s", i+1, strings.Trim(spdxIDChars.ReplaceAllString(p.Name, "-"), "-"))
		decl := "NOASSERTION"
		var parts []string
		for _, l := range p.Licenses {
			if spdxLicenseID.MatchString(l) {
				parts = append(parts, l)
				continue
			}
			lid := "LicenseRef-" + strings.Trim(spdxIDChars.ReplaceAllString(l, "-"), "-")
			parts = append(parts, lid)
			if !seenExtra[lid] {
				seenExtra[lid] = true
				extra = append(extra, extracted{ID: lid, Text: l, Name: l})
			}
		}
		if len(parts) == 1 {
			decl = parts[0]
		} else if len(parts) > 1 {
			decl = "(" + strings.Join(parts, " AND ") + ")"
		}
		sp := pkg{Name: p.Name, SPDXID: id, VersionInfo: p.Version, DownloadLocation: "NOASSERTION", LicenseConcluded: "NOASSERTION",
			LicenseDeclared: decl, CopyrightText: "NOASSERTION", Comment: "Typ " + p.Type}
		if p.PURL != "" {
			sp.ExternalRefs = []ref{{"PACKAGE-MANAGER", "purl", p.PURL}}
		}
		packages = append(packages, sp)
		if img, ok := images[p.Image]; ok {
			rels = append(rels, rel{img, "CONTAINS", id})
		} else {
			rels = append(rels, rel{"SPDXRef-DOCUMENT", "DESCRIBES", id})
		}
	}
	if packages == nil {
		packages = []pkg{}
	}
	doc["packages"] = packages
	doc["relationships"] = rels
	if len(extra) > 0 {
		doc["hasExtractedLicensingInfos"] = extra
	}
	return json.MarshalIndent(doc, "", "  ")
}

// CycloneDX writes a CycloneDX 1.6 JSON document.
func CycloneDX(info DocumentInfo, pkgs []Package) ([]byte, error) {
	type lic struct {
		License map[string]string `json:"license"`
	}
	type prop struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	type comp struct {
		Type       string `json:"type"`
		BomRef     string `json:"bom-ref"`
		Name       string `json:"name"`
		Version    string `json:"version,omitempty"`
		PURL       string `json:"purl,omitempty"`
		Licenses   []lic  `json:"licenses,omitempty"`
		Properties []prop `json:"properties,omitempty"`
	}
	comps := make([]comp, 0, len(pkgs))
	for i, p := range pkgs {
		c := comp{Type: "library", BomRef: fmt.Sprintf("pkg-%d", i+1), Name: p.Name, Version: p.Version, PURL: p.PURL}
		for _, l := range p.Licenses {
			if spdxLicenseID.MatchString(l) {
				c.Licenses = append(c.Licenses, lic{map[string]string{"id": l}})
			} else {
				c.Licenses = append(c.Licenses, lic{map[string]string{"name": l}})
			}
		}
		if p.Image != "" {
			c.Properties = append(c.Properties, prop{"con10er:image", p.Image})
		}
		if p.Type != "" {
			c.Properties = append(c.Properties, prop{"con10er:package-type", p.Type})
		}
		comps = append(comps, c)
	}
	doc := map[string]any{
		"bomFormat": "CycloneDX", "specVersion": "1.6", "serialNumber": "urn:uuid:" + info.SerialID, "version": 1,
		"metadata": map[string]any{
			"timestamp": info.Created.UTC().Format(time.RFC3339),
			"tools":     map[string]any{"components": []map[string]string{{"type": "application", "name": "CON10ER", "version": info.Tool}}},
			"component": map[string]string{"type": "application", "bom-ref": "root", "name": info.Name},
		},
		"components": comps,
	}
	return json.MarshalIndent(doc, "", "  ")
}
