---
title: Manifeste anwenden
summary: YAML-Manifeste in den Cluster bringen, vorher mit einem Dry-Run im Cluster prüfen und die Änderungen als Diff sehen.
order: 20
runtimes: [kubernetes]
related: [kubernetes/workloads, hosts/kubernetes]
open_in: /kubernetes/workloads
open_in_label: Workloads
keywords: [kubernetes, manifest, yaml, kubectl apply, server-side apply, dry-run, diff, rollout, field manager, feldverwalter]
updated: 0.2.0
questions: Wie wende ich ein Kubernetes-Manifest an? | Was macht der Dry-Run?
---

Mit **Manifest anwenden** bringst du YAML in den Cluster, so wie mit `kubectl apply`. Du siehst vorher, was sich ändert, und CON10ER prüft alles im Cluster, bevor etwas gespeichert wird.

## So wendest du ein Manifest an {#anwenden}

1. Öffne **Workloads** und wähle oben den Namespace. [In CON10ER öffnen: Workloads](app:/kubernetes/workloads)
2. Füge rechts unter **Manifest anwenden** dein YAML ein oder klicke auf **Datei laden**. Mehrere Objekte trennst du mit `---`.
3. Klicke auf **Prüfen (Dry-Run)**. CON10ER zeigt danach den **Diff**.
4. Lies die Liste der Objekte: **neu**, **geändert** oder **unverändert**.
5. Lass **Auf Rollout warten und Status zeigen** an, wenn du sehen willst, ob die neuen Pods hochkommen.
6. Klicke auf **2 Objekte anwenden** (die Zahl hängt von deinem Manifest ab).

Objekte ohne `metadata.namespace` landen im gewählten Namespace. Steht oben **Alle**, nimmt CON10ER den Namespace des ausgewählten Workloads.

## Was der Dry-Run prüft {#dry-run}

Der Dry-Run läuft im Cluster selbst (server-seitig). Der API-Server prüft das Schema, die Admission-Regeln und die Rechte des Dienstkontos, speichert aber nichts. Zeigt CON10ER „Dry-Run ok · Schema und Rechte geprüft“, wird das Anwenden mit großer Wahrscheinlichkeit klappen.

Schlägt der Dry-Run fehl, steht die Meldung des Clusters darunter, zum Beispiel ein Tippfehler im Feldnamen oder ein fehlendes Recht.

## Den Diff lesen {#diff}

Der Diff vergleicht das Objekt, wie es jetzt im Cluster steht, mit dem Ergebnis des Dry-Runs. Rote Zeilen mit `-` fallen weg, grüne mit `+` kommen dazu. Bei neuen Objekten ist alles grün. Felder, die der Cluster selbst pflegt (Status, Zeitstempel, Versionen), blendet CON10ER aus.

## Rollout abwarten {#rollout}

Mit **Auf Rollout warten** wartet CON10ER nach dem Anwenden bis zu zwei Minuten, bis Deployments, StatefulSets und DaemonSets fertig ausgerollt sind. Danach steht für jedes Objekt „ausgerollt“ oder wie weit es gekommen ist. Hängt ein Rollout, schau dir auf derselben Seite die Pods des Workloads an.

## Wem gehören die Felder? {#feldverwalter}

CON10ER nutzt **server-seitiges Apply** mit dem Feldverwalter `con10er`. Kubernetes merkt sich dann, dass die Felder aus deinem Manifest CON10ER gehören. Gehörte ein Feld vorher jemand anderem, zum Beispiel `kubectl`, übernimmt CON10ER es (wie `kubectl apply --server-side --force-conflicts`).

> [!ACHTUNG]
> Pflegt ein anderes Werkzeug dieselben Objekte, etwa Argo CD oder Flux, kann es deine Änderung wieder zurücksetzen. Ändere solche Objekte besser dort, wo sie herkommen.

## Mit dem Assistenten {#assistent}

Der KI-Assistent kann Workloads, Pods, Logs, Services und Nodes lesen und mit den Werkzeugen `k8s_restart_workload`, `k8s_scale_workload` und `k8s_apply_manifest` Änderungen vorschlagen. Änderungen laufen immer als Plan, den Menschen freigeben. Beim Manifest macht der Assistent vorher einen Dry-Run, und der Plan zeigt den Diff.

Angewendete Manifeste, Neustarts und Skalierungen stehen im **Audit-Log**.
