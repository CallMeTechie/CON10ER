package server

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"
)

// TestToolInventory checks that every operation of the API is either
// covered by a tool of the assistant or excluded with a reason, and that
// docs/assistent-werkzeuge.md is up to date (UPDATE_TOOL_DOC=1 rewrites it).
func TestToolInventory(t *testing.T) {
	ops := apiOperations()
	tools := append(assistantTools(), internalTools...)
	covered := map[string][]string{}
	names := map[string]bool{}
	for _, tl := range tools {
		if names[tl.name] {
			t.Errorf("tool %s defined twice", tl.name)
		}
		names[tl.name] = true
		for _, op := range tl.ops {
			if _, ok := ops[op]; !ok {
				t.Errorf("tool %s names unknown operation %s", tl.name, op)
			}
			covered[op] = append(covered[op], tl.name)
		}
		if tl.description == "" || tl.title == "" {
			t.Errorf("tool %s lacks title or description", tl.name)
		}
		if tl.api != nil && tl.category != catRead && tl.api.summary == "" {
			t.Errorf("changing tool %s has no summary", tl.name)
		}
		if tl.api != nil {
			o := ops[tl.api.op]
			for _, p := range o.Params {
				if _, clash := o.bodyProps(nil)[p.Name]; clash {
					t.Errorf("tool %s: parameter %s also in the body", tl.name, p.Name)
				}
			}
		}
	}
	for id := range ops {
		reason, excluded := excludedOperations[id]
		switch {
		case len(covered[id]) == 0 && !excluded:
			t.Errorf("operation %s is neither covered by a tool nor excluded (excludedOperations)", id)
		case len(covered[id]) > 0 && excluded:
			t.Errorf("operation %s is covered by %v and excluded", id, covered[id])
		case excluded && strings.TrimSpace(reason) == "":
			t.Errorf("operation %s excluded without reason", id)
		}
	}
	for id := range excludedOperations {
		if _, ok := ops[id]; !ok {
			t.Errorf("excluded operation %s does not exist", id)
		}
	}

	doc := inventoryDoc(ops, tools, covered)
	path := filepath.Join("..", "..", "docs", "assistent-werkzeuge.md")
	if os.Getenv("UPDATE_TOOL_DOC") != "" {
		if err := os.WriteFile(path, []byte(doc), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	cur, err := os.ReadFile(path)
	if err != nil || string(cur) != doc {
		t.Errorf("%s is out of date: run UPDATE_TOOL_DOC=1 go test ./internal/server -run TestToolInventory", path)
	}
}

var riskNames = map[string]string{"low": "niedrig", "medium": "mittel", "high": "hoch", "critical": "kritisch", "human": "DU"}

func inventoryDoc(ops map[string]apiOp, tools []toolDef, covered map[string][]string) string {
	byName := map[string]toolDef{}
	for _, tl := range tools {
		byName[tl.name] = tl
	}
	var b strings.Builder
	b.WriteString(inventoryIntro)
	tags := map[string][]apiOp{}
	for _, o := range ops {
		tag := "sonstige"
		if len(o.Tags) > 0 {
			tag = o.Tags[0]
		}
		tags[tag] = append(tags[tag], o)
	}
	keys := make([]string, 0, len(tags))
	for k := range tags {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	nCovered, nExcluded := 0, 0
	for _, k := range keys {
		list := tags[k]
		sort.Slice(list, func(i, j int) bool { return list[i].Path+list[i].Method < list[j].Path+list[j].Method })
		fmt.Fprintf(&b, "\n### %s\n\n| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |\n|---|---|---|---|---|---|\n", k)
		for _, o := range list {
			ts := covered[o.ID]
			if len(ts) == 0 {
				nExcluded++
				fmt.Fprintf(&b, "| `%s` | `%s %s` | – | ausgeschlossen | – | %s |\n", o.ID, o.Method, o.Path, excludedOperations[o.ID])
				continue
			}
			nCovered++
			slices.Sort(ts)
			var tn, cats, risks, notes []string
			for _, n := range ts {
				tl := byName[n]
				tn = append(tn, "`"+n+"`")
				cat := map[string]string{catRead: "lesen (automatisch)", catChange: "Freigabe", catCritical: "Freigabe (kritisch)"}[tl.category]
				risk := "–"
				if tl.category != catRead {
					r := tl.risk
					if r == "" {
						r = stepRisk(n, tl.category)
					}
					risk = riskNames[string(r)]
				}
				cats, risks, notes = appendUnique(cats, cat), appendUnique(risks, risk), appendUnique(notes, tl.title)
			}
			fmt.Fprintf(&b, "| `%s` | `%s %s` | %s | %s | %s | %s |\n", o.ID, o.Method, o.Path, strings.Join(tn, ", "),
				strings.Join(cats, ", "), strings.Join(risks, ", "), strings.Join(notes, "; "))
		}
	}
	var extra []string
	for _, tl := range tools {
		if len(tl.ops) == 0 {
			extra = append(extra, fmt.Sprintf("- `%s` – %s", tl.name, tl.title))
		}
	}
	sort.Strings(extra)
	fmt.Fprintf(&b, "\n## Werkzeuge ohne eigene Operation\n\n%s\n\n## Summe\n\n%d Operationen: %d mit Werkzeug, %d ausgeschlossen. %d Werkzeuge.\n",
		strings.Join(extra, "\n"), len(ops), nCovered, nExcluded, len(tools))
	return b.String()
}

const inventoryIntro = `# Werkzeuge des KI-Assistenten

Diese Datei wird aus dem Code erzeugt (` + "`UPDATE_TOOL_DOC=1 go test ./internal/server -run TestToolInventory`" + `).
Der Test schlägt fehl, sobald eine Operation der REST-API (` + "`api/openapi.yaml`" + `) weder von einem Werkzeug
abgedeckt noch hier mit Grund ausgeschlossen ist.

Der eingebaute Chat und MCP-Clients (Claude Code, Codex …) nutzen denselben Katalog. Jedes Werkzeug ruft die
Operation der API mit den Rechten des Aufrufers auf; Rechteprüfung, Schutzregeln, Validierung und Audit sind
also genau die der API.

## Regeln

- **Lesen** läuft sofort. **Ändern** führt nichts aus, sondern wird ein Schritt eines Plans (Freigabe-Anfrage);
  er läuft erst, wenn Menschen ihn freigeben – mit Wartungsfenstern, Tageslimit, Backup vor Änderungen und
  Healthcheck nach Deploys wie bisher. Stufe „kritisch“ braucht nach den Standardregeln zwei Freigaben.
- **Risiko** im Plan: niedrig, mittel, hoch, kritisch – und **DU** für Schritte, die ein Mensch erledigt.
- **Schritte für Menschen (DU)**: ` + "`human_step`" + ` mit kind ` + "`manual`" + ` (Anweisung und Link in die Oberfläche),
  ` + "`host_key`" + ` (Host-Schlüssel abrufen und Fingerprint bestätigen) oder ` + "`secret`" + ` (geheimen Wert eintragen). Der Plan
  hält dort an (Status ` + "`waiting`" + `) und läuft weiter, wenn die Person den Schritt erledigt oder CON10ER ihn als erledigt
  erkennt (z. B. Agent verbunden). Werkzeuge fügen solche Schritte selbst ein: ` + "`backup_target_create`" + ` für SFTP
  (Host-Schlüssel vorher, öffentlichen Schlüssel eintragen danach, restic-Passwort vorher), ` + "`environment_create`" + ` für
  Agent-Hosts (Agent-Befehl ausführen). Freigegeben wird wie bisher ein Anfang des Plans.
- **Secrets**: Werte in Werkzeug-Argumenten werden im Plan versiegelt, nie zurückgegeben, nie geloggt und in Plänen
  und Audit geschwärzt. Besser trägt ein Mensch sie in einem DU-Schritt ein (` + "`\"$step:N\"`" + `), dann sieht das
  Modell sie nie. ` + "`\"$result:N\"`" + ` übernimmt die ID, die ein früherer Schritt anlegt.
- **Benutzer, Gruppen, Rollen**: lesen ja; ändern nur Benutzer (ohne Passwort und MFA), Gruppen, Mitgliedschaften
  und Rollen-Zuweisungen, jeweils kritisch und nie für das eigene Konto oder eine eigene Gruppe – der Assistent
  hebt seine eigenen Rechte nie an. Rollen-Definitionen, Dienstkonten, Tokens, Anmeldung und die Regeln des
  Assistenten selbst bleiben Menschen vorbehalten.
- **Laufzeiten**: Docker und Podman (Socket, Agent, Docker-TCP mit TLS) über dieselben Werkzeuge; Werkzeuge
  weiterer Laufzeiten (Swarm, Kubernetes) kommen mit ihren Operationen in denselben Katalog.

## Operationen
`
