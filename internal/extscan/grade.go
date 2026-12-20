package extscan

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/x509"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// Grades from best to worst.
var Grades = []string{"A+", "A", "B", "C", "D", "F"}

// GradeRank is 0 for A+ … 5 for F (-1 unknown).
func GradeRank(g string) int { return slices.Index(Grades, g) }

// ExpiryWarnDays is the warning time: a certificate that runs out sooner caps the grade at B
// and is a finding of severity high.
const ExpiryWarnDays = 14

// Grade rates a report. The rubric (also in docs/externer-scan-api.md):
//
//	F  HTTPS not reachable, certificate expired, not valid for the
//	   domain or not trusted (self-signed, incomplete chain), Docker API
//	   without TLS (2375) open
//	D  only TLS 1.0/1.1, Docker API with TLS (2376) open
//	C  TLS 1.0 or 1.1 still offered, a database or metrics port open
//	   (3306, 5432, 6379, 27017, 9090, 9100), RSA key under 2048 bit
//	B  weak cipher suites, no redirect from HTTP to HTTPS, certificate
//	   runs out within 14 days, FTP or Telnet open, three or more
//	   security headers missing
//	A  none of the above
//	A+ A, all six security headers set (HSTS at least 180 days) and no
//	   open port to review
//
// The worst cap wins; Reasons lists every cap that applied.
func Grade(r Report) (string, []string) {
	reasons := []string{}
	worst := 1 // A
	limit := func(g, reason string) {
		reasons = append(reasons, g+": "+reason)
		if i := GradeRank(g); i > worst {
			worst = i
		}
	}
	if r.Error != "" {
		return "", reasons
	}
	tlsOK := r.TLS != nil && r.TLS.Reachable
	if !tlsOK {
		limit("F", "HTTPS (Port 443) nicht erreichbar")
	}
	if c := r.Certificate; c != nil {
		if c.Expired {
			limit("F", "Zertifikat abgelaufen")
		}
		if !c.HostnameMatch {
			limit("F", "Zertifikat gilt nicht für "+r.Domain)
		}
		if !c.ChainValid && !c.Expired {
			limit("F", "Zertifikat nicht vertrauenswürdig")
		}
		if !c.Expired && c.DaysLeft < ExpiryWarnDays {
			limit("B", fmt.Sprintf("Zertifikat läuft in %d Tagen ab", c.DaysLeft))
		}
		if c.KeyType == "RSA" && c.KeyBits > 0 && c.KeyBits < 2048 {
			limit("C", fmt.Sprintf("RSA-Schlüssel mit nur %d Bit", c.KeyBits))
		}
	}
	if tlsOK {
		old, modern := oldVersions(r.TLS)
		switch {
		case len(old) > 0 && !modern:
			limit("D", "nur "+strings.Join(old, " und "))
		case len(old) > 0:
			limit("C", strings.Join(old, " und ")+" noch aktiv")
		}
		if len(r.TLS.WeakCiphers) > 0 {
			limit("B", "schwache Cipher-Suites")
		}
	}
	var crit []string
	for _, p := range r.Ports {
		if !p.Open {
			continue
		}
		switch {
		case p.Port == 2375:
			limit("F", "Docker-API ohne TLS offen (2375)")
		case p.Port == 2376:
			limit("D", "Docker-API offen (2376)")
		case p.Risk == RiskCritical:
			crit = append(crit, strconv.Itoa(p.Port))
		case p.Risk == RiskHigh:
			limit("B", p.Service+" offen ("+strconv.Itoa(p.Port)+")")
		}
	}
	if len(crit) > 0 {
		limit("C", "Datenbank- oder Metrik-Port offen ("+strings.Join(crit, ", ")+")")
	}
	if rd := r.Redirect; rd != nil && rd.HTTPReachable && !rd.ToHTTPS {
		limit("B", "keine Umleitung von HTTP auf HTTPS")
	}
	missing := 0
	for _, h := range r.Headers {
		if !h.OK {
			missing++
		}
	}
	if tlsOK && len(r.Headers) == 0 {
		missing = 6
	}
	if missing >= 3 {
		limit("B", fmt.Sprintf("%d von 6 Sicherheits-Headern fehlen", missing))
	}
	if worst == 1 && missing == 0 && !slices.ContainsFunc(r.Ports, func(p PortResult) bool { return p.Open && p.Risk != RiskOK }) {
		worst = 0
	}
	return Grades[worst], reasons
}

// oldVersions returns the offered versions before TLS 1.2 and whether
// TLS 1.2 or 1.3 is offered.
func oldVersions(t *TLSInfo) ([]string, bool) {
	var old []string
	modern := false
	for _, v := range slices.Backward(t.Versions) {
		if !v.Supported {
			continue
		}
		if v.Version == "TLS 1.0" || v.Version == "TLS 1.1" {
			old = append(old, v.Version)
		} else {
			modern = true
		}
	}
	return old, modern
}

func keyOf(c *x509.Certificate) (string, int) {
	switch k := c.PublicKey.(type) {
	case *rsa.PublicKey:
		return "RSA", k.N.BitLen()
	case *ecdsa.PublicKey:
		return "ECDSA", k.Curve.Params().BitSize
	case ed25519.PublicKey:
		return "Ed25519", 256
	}
	return c.PublicKeyAlgorithm.String(), 0
}

// findings lists the problems of a report.
func findings(r Report) []Finding {
	out := []Finding{}
	add := func(id, area, sev, title, why, fix string) {
		out = append(out, Finding{ID: id, Area: area, Severity: sev, Title: title, Why: why, Fix: fix})
	}
	if r.TLS == nil || !r.TLS.Reachable {
		add("ext-https-unreachable", AreaTLS, SevCritical, "HTTPS nicht erreichbar",
			"Ohne HTTPS gehen Anmeldungen und Daten im Klartext über das Netz.",
			"Einen Proxy-Host mit Zertifikat für die Domain anlegen (CON10ER › Domains).")
	}
	if c := r.Certificate; c != nil {
		switch {
		case c.Expired:
			add("ext-cert-expired", AreaCertificate, SevCritical, "Zertifikat abgelaufen",
				"Browser zeigen eine Warnung; Clients brechen die Verbindung ab.",
				"Zertifikat erneuern (Domains › Zertifikat › Erneuern) und die Ursache der fehlgeschlagenen Erneuerung prüfen.")
		case c.DaysLeft < ExpiryWarnDays:
			add("ext-cert-expiring", AreaCertificate, SevHigh, fmt.Sprintf("Zertifikat läuft in %d Tagen ab", c.DaysLeft),
				"Läuft die automatische Erneuerung nicht, ist die Seite bald nicht mehr erreichbar.",
				"Erneuerung prüfen (HTTP-01/DNS-01) und das Zertifikat jetzt erneuern.")
		case c.DaysLeft < 30:
			add("ext-cert-expiring", AreaCertificate, SevMedium, fmt.Sprintf("Zertifikat läuft in %d Tagen ab", c.DaysLeft),
				"Let's Encrypt erneuert 30 Tage vor Ablauf – ist die Erneuerung schon fällig, schlägt sie womöglich fehl.",
				"Erneuerung prüfen (HTTP-01/DNS-01).")
		}
		if !c.HostnameMatch {
			add("ext-cert-hostname", AreaCertificate, SevCritical, "Zertifikat gilt nicht für "+r.Domain,
				"Browser zeigen eine Warnung – oder jemand liefert das falsche Zertifikat aus.",
				"Ein Zertifikat für die Domain ausstellen (auch als SAN eines anderen Zertifikats).")
		}
		if !c.ChainValid && !c.Expired {
			title := "Zertifikatskette nicht vertrauenswürdig"
			if c.SelfSigned {
				title = "Selbst signiertes Zertifikat"
			}
			add("ext-cert-chain", AreaCertificate, SevHigh, title,
				"Clients können nicht prüfen, wer antwortet; Angreifer im Netz fallen nicht auf.",
				"Ein Zertifikat einer öffentlichen CA verwenden und die Zwischenzertifikate mitliefern (fullchain).")
		}
		if c.KeyType == "RSA" && c.KeyBits > 0 && c.KeyBits < 2048 {
			add("ext-cert-weak-key", AreaCertificate, SevMedium, fmt.Sprintf("RSA-Schlüssel mit %d Bit", c.KeyBits),
				"Kurze Schlüssel gelten als zu schwach.", "Ein Zertifikat mit RSA 2048+ oder ECDSA ausstellen.")
		}
	}
	if t := r.TLS; t != nil && t.Reachable {
		if old, _ := oldVersions(t); len(old) > 0 {
			add("ext-tls-old", AreaTLS, SevHigh, strings.Join(old, " und ")+" noch aktiv",
				"Die alten Versionen haben bekannte Schwächen (BEAST, POODLE); Browser nutzen sie seit 2020 nicht mehr.",
				"Im Proxy nur TLS 1.2 und 1.3 erlauben.")
		}
		if len(t.WeakCiphers) > 0 {
			add("ext-tls-weak-ciphers", AreaTLS, SevMedium, "Schwache Cipher-Suites ("+strconv.Itoa(len(t.WeakCiphers))+")",
				"Suites ohne Forward Secrecy, mit CBC/SHA-1, 3DES oder RC4 erlauben das Mitlesen unter Umständen.",
				"Nur ECDHE mit AES-GCM oder ChaCha20 erlauben (Mozilla „intermediate“).")
		}
		if !t.OCSPStapled {
			add("ext-tls-no-ocsp", AreaTLS, SevInfo, "Kein OCSP-Stapling",
				"Clients fragen den Sperrstatus selbst bei der CA nach – langsamer und weniger privat.",
				"OCSP-Stapling im Proxy einschalten (sofern die CA OCSP anbietet).")
		}
	}
	for _, p := range r.Ports {
		if !p.Open || p.Risk == RiskOK {
			continue
		}
		sev := SevLow
		switch p.Risk {
		case RiskCritical:
			sev = SevCritical
		case RiskHigh:
			sev = SevHigh
		}
		why := "Der Port ist aus dem Internet erreichbar."
		fix := "Den Port in der Firewall schließen oder nur für bekannte Adressen öffnen."
		switch {
		case p.Port == 2375 || p.Port == 2376:
			why = "Wer die Docker-API erreicht, startet Container mit Host-Rechten – das ist die Übernahme des Servers."
			fix = "Die Docker-API nie ins Internet veröffentlichen; CON10ER nutzt den Agent oder SSH."
		case p.Risk == RiskCritical:
			why = p.Service + " gehört nicht ins Internet: Anmeldungen werden durchprobiert, Lücken direkt ausgenutzt."
			fix = "Den Port schließen (Port nur an 127.0.0.1 oder ein internes Netz binden) und über VPN/Tunnel zugreifen."
		case p.Port == 22:
			why = "SSH für alle offen wird ständig durchprobiert."
			fix = "Nur Schlüssel erlauben und den Zugang auf bekannte Adressen oder ein VPN begrenzen."
		}
		add("ext-port-"+strconv.Itoa(p.Port), AreaPorts, sev, fmt.Sprintf("Port %d (%s) offen", p.Port, p.Service), why, fix)
	}
	if rd := r.Redirect; rd != nil && rd.HTTPReachable && !rd.ToHTTPS {
		add("ext-http-no-redirect", AreaHTTP, SevMedium, "Keine Umleitung von HTTP auf HTTPS",
			"Wer http:// eintippt, bleibt unverschlüsselt.", "Im Proxy-Host „HTTP auf HTTPS umleiten“ einschalten.")
	}
	for _, h := range r.Headers {
		if h.OK {
			continue
		}
		sev := SevLow
		if h.Name == HeaderHSTS || h.Name == HeaderCSP {
			sev = SevMedium
		}
		add("ext-header-"+strings.ToLower(h.Name), AreaHeaders, sev, h.Name+" fehlt", headerWhy(h.Name),
			"Den Header im Proxy-Host setzen (Domain › Sicherheits-Header).")
	}
	if versionLeak(r.Server) || r.PoweredBy != "" {
		v := strings.TrimSpace(r.Server + " " + r.PoweredBy)
		add("ext-banner", AreaHTTP, SevLow, "Server nennt seine Software ("+v+")",
			"Mit Name und Version suchen Angreifer gezielt nach passenden Lücken.",
			"Server-Version ausblenden (server_tokens off) und X-Powered-By entfernen.")
	}
	slices.SortStableFunc(out, func(a, b Finding) int { return sevRank(b.Severity) - sevRank(a.Severity) })
	return out
}

func headerWhy(name string) string {
	switch name {
	case HeaderHSTS:
		return "Ohne HSTS kann ein Angreifer im Netz den ersten Aufruf auf HTTP umbiegen."
	case HeaderCSP:
		return "Ohne CSP führt der Browser eingeschleustes Script ohne Rückfrage aus."
	case HeaderXCTO:
		return "Ohne nosniff raten Browser den Dateityp – hochgeladene Dateien werden zu Script."
	case HeaderFrame:
		return "Die Seite lässt sich unsichtbar in fremde Seiten einbetten (Clickjacking)."
	case HeaderReferrer:
		return "Vollständige URLs mit Pfad und Parametern gehen an fremde Seiten."
	}
	return "Kamera, Mikrofon und Standort sind für eingebettete Inhalte nicht gesperrt."
}

func sevRank(s string) int {
	return map[string]int{SevCritical: 5, SevHigh: 4, SevMedium: 3, SevLow: 2, SevInfo: 1}[s]
}

// Counts are findings per severity.
type Counts struct {
	Critical int `json:"critical"`
	High     int `json:"high"`
	Medium   int `json:"medium"`
	Low      int `json:"low"`
	Info     int `json:"info"`
}

// Count counts the findings of a report.
func Count(fs []Finding) Counts {
	var c Counts
	for _, f := range fs {
		switch f.Severity {
		case SevCritical:
			c.Critical++
		case SevHigh:
			c.High++
		case SevMedium:
			c.Medium++
		case SevLow:
			c.Low++
		default:
			c.Info++
		}
	}
	return c
}
