package server

import (
	"context"
	"fmt"
	"strings"

	"github.com/callmetechie/con10er/internal/auth"
	"github.com/callmetechie/con10er/internal/dnsserver"
	"github.com/callmetechie/con10er/internal/store"
)

// Assistant tools of M28: the same wizard as in the web interface, via chat,
// MCP and REST. Reading and live checks run directly; every change is a
// plan step. Entering the delegation at the registrar is a step for a
// person ("DU") that completes by itself once the parent zone's name
// servers show the delegation.

func init() {
	excludedOperations["revealDNSTsigKey"] = "TSIG-Schlüssel (Secret) zeigt CON10ER nur Menschen im Browser"
	excludedOperations["listDNSAccessZones"] = "Den Zugang zum DNS-Anbieter gibt nur ein Mensch ein; vorhandene Zonen zeigt dns_zone_list"
	excludedOperations["takeOverDNSZones"] = "Mit einem Zugang mehrere Zonen übernehmen macht nur ein Mensch in der Oberfläche"
}

func dnsTools() []toolDef {
	return []toolDef{
		readTool("dns_server_status", "getDNSServer", auth.PermDNSRead, "Status des DNS-Servers",
			withDesc("Ob der eingebaute DNS-Server lauscht (Port 53), mit Fehler, öffentlicher IPv4/IPv6 des Servers und NAT-Verdacht.")),
		readTool("dns_zone_list", "listDNSZones", auth.PermDNSRead, "DNS-Zonen auflisten",
			withDesc("Alle DNS-Zonen mit Weg (provider = Wildcard beim Anbieter, authoritative = CON10ER als DNS-Server), Zustand, "+
				"Anbieter, Token-Status und den letzten Prüfergebnissen.")),
		readTool("dns_zone_get", "getDNSZone", auth.PermDNSRead, "DNS-Zone lesen"),
		readTool("dns_record_list", "listDNSRecords", auth.PermDNSRead, "Einträge einer DNS-Zone",
			withDesc("Einträge einer Zone, für die CON10ER der DNS-Server ist: erzeugte (NS, Glue), aus Projekten, manuelle und DNS-01, mit Serial.")),
		readTool("dns_check", "lookupDNS", auth.PermDNSRead, "DNS live prüfen",
			withDesc("Fragt 1.1.1.1, 8.8.8.8, 9.9.9.9 und OpenDNS (mit authoritative auch die Nameserver der übergeordneten Zone) "+
				"nach einem Eintrag und vergleicht mit values: so siehst du, ob eine Delegation, ein Glue- oder Wildcard-Eintrag "+
				"schon überall sichtbar ist (\"x von 5\") und wann alte Caches ablaufen (staleUntil).")),
		readTool("dns_zone_check", "checkDNSZone", auth.PermDNSRead, "DNS-Zone prüfen",
			withDesc("Live-Prüfung einer Zone: prerequisites (öffentliche IP, Port 53 über UDP und TCP; method resolver ist ein "+
				"Beweis von außen, self nur ein Test vom Server selbst), delegation (NS und Glue bei Resolvern und der übergeordneten "+
				"Zone), wildcard (Zonen beim Anbieter), final (Testabfragen, AXFR für Fremde verweigert) und transfer (zweiter Nameserver).")),
		readTool("dns_token_check", "checkDNSZoneToken", auth.PermDNSManage, "Anbieter-Token prüfen",
			withDesc("Prüft das gespeicherte API-Token des DNS-Anbieters und seinen Zugriff auf die Zone; ändert nichts beim Anbieter.")),
		dnsZoneCreateTool(),
		changeTool("dns_zone_update", "updateDNSZone", auth.PermDNSManage, "DNS-Zone ändern", "DNS-Zone {zone} ändern",
			withSecrets("token"), withRisk(medium), withDrop("assistantNames"),
			withDesc("Ändert eine Zone: Anbieter und Token, Wildcard-Namen, Ziel-IPs, DynDNS, zweiter Nameserver "+
				"(secondaryName, secondaryIps dürfen die Zone per AXFR abholen), TSIG und NOTIFY, state active beendet die Einrichtung.")),
		criticalTool("dns_zone_delete", "deleteDNSZone", auth.PermDNSManage, "DNS-Zone löschen",
			"DNS-Zone {zone} löschen (der DNS-Server antwortet nicht mehr dafür)"),
		changeTool("dns_wildcard_apply", "applyDNSWildcard", auth.PermDNSManage, "Wildcard per API eintragen",
			"Wildcard-Einträge der Zone {zone} beim Anbieter setzen", withRisk(medium),
			withDesc("Setzt die Wildcard-Einträge (A/AAAA auf die Server-IP) über die API des Anbieters (\"Per API eintragen\").")),
		changeTool("dns_delegation_apply", "applyDNSDelegation", auth.PermDNSManage, "Delegation per API eintragen",
			"NS- und Glue-Einträge für {zone} in der übergeordneten Zone setzen", withRisk(high),
			withDesc("Trägt die Delegation (NS und Glue) über die API des Anbieters der übergeordneten Zone ein, wenn diese als "+
				"Zone mit Token eingerichtet ist (delegationVia der Zone). Sonst ist es ein Schritt für einen Menschen.")),
		changeTool("dns_record_create", "createDNSRecord", auth.PermDNSManage, "DNS-Eintrag anlegen",
			"Eintrag {name} {type} {value} in {zone} anlegen", withRisk(low)),
		changeTool("dns_record_delete", "deleteDNSRecord", auth.PermDNSManage, "DNS-Eintrag löschen",
			"Eintrag {recordId} aus {zone} löschen", withRisk(medium)),

		// Wildcard certificates of CON10ER Edge (M36).
		readTool("wildcard_list", "listEdgeWildcards", auth.PermDNSRead, "Wildcard-Zertifikate",
			withDesc("Wildcard-Zertifikate (*.domain und domain) von CON10ER Edge mit Weg (provider_api = Zone beim Anbieter, "+
				"CON10ER setzt den Eintrag über dessen API, con10er_dns = Zone im CON10ER-DNS, "+
				"rfc2136 = DNS-Server des Kunden mit TSIG, cname = CNAME _acme-challenge beim Anbieter auf die CON10ER-Zone), "+
				"Ziel des CNAME (cnameTarget), Anbieter, Zustand (setup = wird eingerichtet), Zertifikat (gültig bis, letzter Fehler), "+
				"abgedeckte Routen und letzte Live-Prüfung; dazu, ob die Edition Wildcards enthält (licensed) und der Eingang.")),
		readTool("wildcard_check", "checkEdgeWildcard", auth.PermDNSRead, "Wildcard-Weg live prüfen",
			withDesc("Live-Prüfung des Wegs: provider_api prüft Zugang, Zone und Rechte beim Anbieter und schreibt einen "+
				"Test-TXT, bis ihn alle Nameserver der Zone zeigen (message sagt, was fehlt); cname fragt 1.1.1.1, 8.8.8.8, 9.9.9.9, OpenDNS und den Nameserver des Anbieters nach dem "+
				"CNAME und schickt einen Test-TXT über die Delegation; con10er_dns prüft DNS-Server, Delegation und einen Test-TXT; "+
				"rfc2136 macht ein Test-Update (anlegen, lesen, löschen) mit dem TSIG-Schlüssel. Schreibt nur kurzlebige Testeinträge.")),
		wildcardCreateTool(),
		criticalTool("wildcard_update", "updateEdgeWildcard", auth.PermDNSManage, "Wildcard-Zertifikat ändern",
			"Weg des Wildcard-Zertifikats {wildcardId} ändern ({method})", withRisk(high), withSecrets("rfc2136.secret"),
			withDesc("Ändert den Weg (method, zoneId, rfc2136) oder schaltet das automatische Holen ein (enabled). Ein leeres "+
				"TSIG-Secret behält das gespeicherte; ein neues gibt ein Mensch ein (human_step kind secret, \"$step:N\").")),
		changeTool("wildcard_issue", "issueEdgeWildcard", auth.PermDNSManage, "Wildcard-Zertifikat holen",
			"Wildcard-Zertifikat {wildcardId} jetzt holen", withRisk(medium),
			withDesc("Schaltet das Wildcard-Zertifikat ein und holt es sofort (nur mit CON10ER Edge als Eingang). Prüfe vorher mit "+
				"wildcard_check; ein fehlender CNAME hält das Zertifikat im Zustand „wartet“, ohne Fehlversuch bei Let’s Encrypt.")),
		criticalTool("wildcard_delete", "deleteEdgeWildcard", auth.PermDNSManage, "Wildcard-Zertifikat entfernen",
			"Wildcard-Zertifikat {wildcardId} entfernen (Routen bekommen wieder eigene Zertifikate)", withRisk(medium)),
	}
}

// humanCheckWildcardCNAME completes when the CNAME of a delegated wildcard is visible.
const humanCheckWildcardCNAME = "wildcard_cname"

func wildcardCreateTool() toolDef {
	return apiTool(apiToolSpec{name: "wildcard_create", op: "createEdgeWildcard", title: "Wildcard-Zertifikat einrichten",
		category: catCritical, perm: auth.PermDNSManage, risk: high, secrets: []string{"rfc2136.secret"},
		summary: "Wildcard-Zertifikat für *.{domain} einrichten ({method})",
		description: "Richtet ein Wildcard-Zertifikat für *.domain und domain ein (Pro-Funktion, nur mit CON10ER Edge). " +
			"method provider_api: die Zone bleibt beim Anbieter und CON10ER setzt den Eintrag selbst über dessen API (am einfachsten); " +
			"dafür braucht es die Zone mit mode provider und API-Zugang (dns_zone_create). " +
			"method con10er_dns: domain liegt in einer Zone des CON10ER-DNS. method cname: die Zone bleibt beim Anbieter; " +
			"ein Mensch trägt dort einmal den CNAME _acme-challenge.<domain> auf <domain mit Bindestrichen>.acme.<CON10ER-Zone> " +
			"ein (CON10ER plant diesen Schritt und macht weiter, sobald der CNAME sichtbar ist). method rfc2136: DNS-Server des " +
			"Kunden mit TSIG-Schlüssel (server, keyName, algorithm, secret; das Secret gibt ein Mensch ein: human_step kind secret, " +
			"\"$step:N\"). enabled true holt das Zertifikat automatisch, sobald der Weg funktioniert.",
		prepare: func(ctx context.Context, h *handlers, args map[string]any, p *toolPrep) error {
			method, _ := args["method"].(string)
			domain, _ := args["domain"].(string)
			domain = strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), "."), "*.")
			if err := dnsserver.ValidZoneName(domain); err != nil {
				return badRequest("domain: " + err.Error())
			}
			if method != "cname" {
				return nil
			}
			zones, err := h.opts.Store.ListDNSZones(ctx)
			if err != nil {
				return err
			}
			zoneID, _ := args["zoneId"].(string)
			var z store.DNSZone
			for _, x := range zones {
				if x.Mode == store.DNSModeAuthoritative && (zoneID == "" || x.ID == zoneID) {
					z = x
					break
				}
			}
			if z.ID == "" {
				return badRequest("Für die CNAME-Delegation braucht CON10ER eine eigene Zone (dns_zone_create mit mode authoritative)")
			}
			target := wildcardTarget(domain, z.Name)
			where := "beim DNS-Anbieter"
			if prov := h.wildcardProvider(ctx, domain, zones); prov != "" {
				where = "bei " + prov
			}
			p.humanAfter = append(p.humanAfter, humanArgs{Kind: humanManual,
				Instruction: "CNAME für " + domain + " " + where + " eintragen: _acme-challenge." + domain + ". CNAME " + target + ".",
				Detail: "Einmalig, TTL 300. Das Token des Anbieters bleibt bei dir. CON10ER prüft über öffentliche Resolver und " +
					"macht weiter, sobald der CNAME sichtbar ist.",
				Link: "/domains/dns/wildcard?domain=" + domain, LinkLabel: "Wildcard-Zertifikat und Live-Prüfung",
				Check: &humanCheck{Kind: humanCheckWildcardCNAME, Name: domain, ZoneID: z.ID}, Perms: []string{auth.PermDNSRead}})
			return nil
		},
	})
}

// delegationStep is the step for a person: enter NS and glue at the
// provider of the parent zone. It completes when the delegation is visible.
func delegationStep(zone, v4, v6 string) humanArgs {
	parent := parentOf(zone)
	var recs []string
	rel := strings.TrimSuffix(zone, "."+parent)
	recs = append(recs, fmt.Sprintf("%s NS ns1.%s.", rel, zone))
	if v4 != "" {
		recs = append(recs, fmt.Sprintf("ns1.%s A %s", rel, v4))
	}
	if v6 != "" {
		recs = append(recs, fmt.Sprintf("ns1.%s AAAA %s", rel, v6))
	}
	return humanArgs{Kind: humanManual,
		Instruction: "Beim Anbieter von " + parent + " die Delegation eintragen: " + strings.Join(recs, "; "),
		Detail:      "TTL 300. CON10ER prüft über öffentliche Resolver und macht weiter, sobald die Nameserver von " + parent + " die Delegation zeigen.",
		Link:        "/domains/dns/new?zone={id}&step=4", LinkLabel: "Einträge und Live-Prüfung",
		Check: &humanCheck{Kind: "dns_delegation", ZoneID: "{id}"}, Perms: []string{auth.PermDNSRead}}
}

func dnsZoneCreateTool() toolDef {
	return apiTool(apiToolSpec{name: "dns_zone_create", op: "createDNSZone", title: "DNS-Zone einrichten", category: catChange,
		perm: auth.PermDNSManage, risk: medium, secrets: []string{"token"}, drop: []string{"assistantNames"},
		summary: "DNS-Zone {name} einrichten ({mode})",
		description: "Richtet eine Zone ein, wie der Assistent \"DNS einrichten\" in der Oberfläche. mode provider: die Domain bleibt beim " +
			"DNS-Anbieter (provider cloudflare, hetzner, inwx, ionos, ovh, desec mit API-Token; strato oder other ohne API), CON10ER prüft " +
			"den Wildcard-Eintrag und setzt ihn auf Wunsch per dns_wildcard_apply. mode authoritative: CON10ER ist der DNS-Server " +
			"für eine delegierte Subdomain wie apps.example.de (empfohlen statt der ganzen Domain); CON10ER plant danach einen " +
			"Schritt für einen Menschen, der NS- und Glue-Einträge beim Anbieter der übergeordneten Zone setzt, und macht weiter, " +
			"sobald die Delegation sichtbar ist. Prüfe vorher mit dns_server_status (öffentliche IP, Port 53).",
		prepare: func(ctx context.Context, h *handlers, args map[string]any, p *toolPrep) error {
			mode, _ := args["mode"].(string)
			name, _ := args["name"].(string)
			if err := dnsserver.ValidZoneName(name); err != nil {
				return badRequest("name: " + err.Error())
			}
			if mode == "authoritative" {
				v4, _ := args["targetIpv4"].(string)
				v6, _ := args["targetIpv6"].(string)
				if v4 == "" && v6 == "" {
					a, b := h.publicIPs(ctx, false)
					if a.IsValid() {
						v4 = a.String()
					}
					if b.IsValid() {
						v6 = b.String()
					}
				}
				p.humanAfter = append(p.humanAfter, delegationStep(strings.ToLower(strings.TrimSuffix(name, ".")), v4, v6))
			}
			return nil
		},
	})
}
