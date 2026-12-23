---
title: Kubernetes-Prüfung
summary: Prüft Kubernetes-Cluster nur lesend – RBAC, Pod-Sicherheit, NetworkPolicies, Requests/Limits, Images und Secrets – mit Begründung und Korrektur je Befund.
order: 65
runtimes: [kubernetes]
related: [schwachstellen/scanner-module, kubernetes/manifeste, kubernetes/workloads, schwachstellen/ausnahmen]
open_in: /scans?tab=kubernetes
open_in_label: Schwachstellen › Kubernetes
keywords: [kubernetes-prüfung, k8s, rbac, cluster-admin, networkpolicy, default-deny, privileged, hostpath, runasnonroot, allowprivilegeescalation, capabilities, requests, limits, latest, digest, secretkeyref, scan_k8s, cnsk]
updated: 0.12.0
questions: Wie sicher ist mein Kubernetes-Cluster eingestellt? | Was prüft die Kubernetes-Prüfung? | Ändert CON10ER etwas im Cluster? | Wie wende ich die vorgeschlagene NetworkPolicy an?
---

Die **Kubernetes-Prüfung** ist ein [Scanner-Modul](hb:schwachstellen/scanner-module). Sie liest die Objekte eines Clusters und prüft sie gegen feste Regeln – **nur lesend**, mit dem Zugang, den die Kubernetes-Umgebung in CON10ER schon hat (Dienstkonto-Token oder kubeconfig). Es braucht keine neuen Zugangsdaten, und im Cluster wird nichts installiert. Sieht die Umgebung nur einige Namespaces, prüft CON10ER nur diese.

## Was sie prüft {#regeln}

| Bereich | Regeln |
|---|---|
| **RBAC** | Konto mit `cluster-admin` (außer `system:`-Konten), Rollen mit `*` bei Verben oder Ressourcen, Rollen, die Secrets lesen dürfen, Rechte für das Dienstkonto `default`, automatisch eingebundenes Dienstkonto-Token |
| **Pod-Sicherheit** | `privileged`, `hostNetwork`/`hostPID`/`hostIPC`, `hostPath`-Volumes (Docker-Socket, `/`, `/etc` = hoch), läuft als root (kein `runAsNonRoot`), `allowPrivilegeEscalation` nicht `false`, zusätzliche Capabilities (`SYS_ADMIN`, `NET_ADMIN` … = hoch), schreibbares Root-Dateisystem |
| **Netzwerk** | Namespaces mit Pods, aber ohne NetworkPolicy; Services vom Typ `LoadBalancer` oder `NodePort` |
| **Ressourcen** | Container ohne CPU-/Speicherlimits oder ohne Requests |
| **Images** | Tag `latest` oder ohne Tag, Image ohne Digest |
| **Secrets** | Passwörter und Tokens als Klartext in `env` statt `valueFrom.secretKeyRef` (der Wert wird nie gespeichert, nur Anfang, Ende und Länge) |

Die Namespaces `kube-system`, `kube-public` und `kube-node-lease` und die Namespaces von Ingress-Controllern (bei NetworkPolicy und NodePort) bleiben außen vor. Was das Konto nicht lesen darf (z. B. ClusterRoleBindings), steht als Hinweis über den Befunden.

Die Regeln stehen als Liste mit Schweregrad, Begründung und Korrektur auch in der API (`GET /api/v1/scan-modules/kubernetes/rules`).

## Befunde lesen {#befunde}

Unter [Schwachstellen › Kubernetes](app:/scans?tab=kubernetes) wählst du den Cluster. Oben stehen die Befunde je Bereich und das Kontingent, darunter die Liste mit Schweregrad, Regel, Bereich und Objekt (Namespace · Objekt). Ein Klick öffnet die Details:

- **Warum das zählt** – was ein Angreifer damit anfangen kann,
- **So behebst du es** – als **Manifest** (z. B. eine NetworkPolicy `default-deny` für „Keine NetworkPolicy“) oder als **Änderung am Objekt** (YAML-Ausschnitt, z. B. `securityContext`),
- **Ausnahme** – nimmt einen Befund für ein Objekt (oder die Regel im Cluster) mit Begründung und Ablaufdatum heraus, siehe [Ausnahmen](hb:schwachstellen/ausnahmen).

Über den Befunden steht die **Einordnung**: Kritische offene Punkte bedeuten „Jetzt handeln“, hohe „Bald beheben“, sonst „Nichts zu tun“. Ausnahmen zählen nicht mit. Mit KI-Zugang erklärt die KI das Ergebnis; sie bekommt nur Regel, allgemeinen Titel, Schweregrad und Anzahl, keine Namen von Clustern, Namespaces oder Objekten. Mehr unter [Einordnung](hb:schwachstellen/scans#einordnung).

## Korrektur anwenden {#anwenden}

**Manifest anwenden** öffnet das Manifest im Dialog [Manifest anwenden](hb:kubernetes/manifeste): erst der **Probelauf** auf dem Server zeigt, was sich im Cluster ändert, angewendet wird erst nach deiner Bestätigung (Recht `stack:deploy`). CON10ER wendet nie etwas von selbst an.

Die vorgeschlagene NetworkPolicy lässt Verkehr innerhalb des Namespaces und vom Namespace des Ingress-Controllers zu. Prüfe vorher, ob andere Namespaces die Pods erreichen müssen (z. B. Monitoring), und ergänze sie.

## Wann sie läuft {#wann}

- **Von Hand:** „Jetzt scannen › Kubernetes-Prüfung“ oder im Reiter selbst.
- **Nach Zeitplan:** unter [Einstellungen › Mandant › Scanner](app:/settings/tenant/scanning?tab=schedule) die Vorlage „Kubernetes-Prüfung (täglich)“ wählen.
- **Nach jedem Manifest:** der Schalter „Nach jedem Manifest prüfen“ startet nach jedem angewendeten Manifest eine Prüfung des Clusters.

Jede Prüfung eines Clusters zählt als **ein Scan** des Kontingents – egal wie viele Namespaces und Objekte er hat. Ist das Kontingent leer, starten Prüfungen von Hand und nach Zeitplan nicht mehr.

## Der Assistent {#assistent}

`scan_k8s` startet eine Prüfung als Plan (mit Preis), `list_module_findings` (Modul `kubernetes`) liest die Befunde, `k8s_fix_suggestion` liefert Manifest oder Änderung zu einem Befund. Anwenden kann der Assistent nur über `k8s_apply_manifest` – mit Probelauf und Freigabe durch einen Menschen.

## Grenzen {#grenzen}

- Die Prüfung sieht die Objekte, nicht das Verhalten: Admission-Controller (Pod Security Admission, Kyverno, OPA) und Laufzeitschutz bleiben außen vor.
- CustomResources (z. B. Policies von Cilium oder Calico) zählen nicht als NetworkPolicy.
- Pods von Jobs und ReplicaSets ohne eigenes Workload-Objekt werden nur für die NetworkPolicy gezählt.
