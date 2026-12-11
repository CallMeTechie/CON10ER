---
title: Workloads und Pods
summary: Deployments, StatefulSets und DaemonSets ansehen, Pods prüfen, Logs lesen, ein Terminal öffnen, neu starten und skalieren.
order: 10
runtimes: [kubernetes]
related: [hosts/kubernetes, kubernetes/manifeste]
open_in: /kubernetes/workloads
open_in_label: Workloads
keywords: [kubernetes, workload, deployment, statefulset, daemonset, pod, crashloopbackoff, restarts, logs, terminal, exec, rollout restart, skalieren, replicas, service, ingress, configmap, secret, node]
updated: 0.2.0
questions: Warum steht mein Pod auf CrashLoopBackOff? | Wie starte ich ein Deployment neu? | Wie öffne ich ein Terminal in einem Pod?
---

Wenn du links einen Kubernetes-Cluster wählst, zeigt die Navigation die Seiten dieses Clusters. Alles, was du hier siehst, kommt live aus dem Cluster. CON10ER speichert davon nichts.

## Namespace wählen {#namespace}

Oben rechts auf jeder Seite wählst du den **Namespace**. **Alle** zeigt alle Namespaces der Reichweite, die du beim [Anbinden](hb:hosts/kubernetes#reichweite) festgelegt hast. CON10ER merkt sich deine Wahl pro Cluster.

In der Zeile unter dem Titel siehst du Name und Version des Clusters, die Zahl der Nodes und auf wie viele Namespaces CON10ER Zugriff hat.

## Workloads {#workloads}

Die Seite **Workloads** listet Deployments, StatefulSets und DaemonSets. Mit den Schaltern über der Tabelle filterst du nach Art.

- **Bereit** zeigt, wie viele Pods bereit sind und wie viele es sein sollen. Grün heißt alles bereit, orange heißt, es fehlen welche.
- **Image** ist das Image des ersten Containers. Hat ein Workload mehrere Container, steht dahinter „+1“ und so weiter.
- **Alter** ist die Zeit seit dem Anlegen (T = Tage).

Klicke auf einen Namen. Darunter erscheinen dann die Pods dieses Workloads.

## Pods {#pods}

Für jeden Pod siehst du den **Status**, die **Restarts**, den **Node** und das **Alter**. Der Status ist derselbe, den `kubectl get pods` zeigt, zum Beispiel `RUNNING`, `PENDING` oder `CRASHLOOPBACKOFF`.

**CrashLoopBackOff** heißt: Der Container startet, stürzt ab, und Kubernetes wartet immer länger bis zum nächsten Versuch. Unter der Tabelle zeigt CON10ER den **letzten Abbruch**: die Meldung, den Exit-Code und wann es war. Hat der Container keine Abbruch-Meldung, nimmt CON10ER die letzte Zeile seines Logs, denn dort steht meist der Fehler.

Die Seite **Pods** zeigt alle Pods des Namespaces. Mit **Nur Probleme** blendest du gesunde Pods aus.

## Logs und Terminal {#logs}

Neben jedem Pod sind zwei Schaltflächen:

- **Logs** öffnet das Log des Pods. Es läuft live mit, du kannst filtern und pausieren. Hat der Pod mehrere Container, wählst du oben den Container.
- **Terminal** öffnet eine Shell im Container (`kubectl exec`). Das geht nur bei laufenden Pods.

Terminal-Sitzungen werden wie bei Containern im Audit-Log vermerkt und, wenn Aufzeichnungen eingeschaltet sind, aufgezeichnet.

## Neu starten, skalieren, YAML {#aktionen}

Über der Pod-Tabelle stehen drei Aktionen:

- **Neu starten** ersetzt die Pods nacheinander durch neue, wie `kubectl rollout restart`. Der Dienst bleibt dabei erreichbar, wenn es mehr als einen Pod gibt.
- **Skalieren** setzt die Zahl der Replicas eines Deployments oder StatefulSets. Mit 0 hältst du alle Pods an. DaemonSets laufen auf jedem Node und lassen sich nicht skalieren.
- **YAML** zeigt das Objekt so, wie es im Cluster steht.

> [!HINWEIS]
> Neu starten und Skalieren landen im Audit-Log. Wer sie nutzen darf, steht unter [Rechte](#rechte).

## Services & Ingress {#services}

Hier siehst du Services mit Typ, Cluster-IP, Ports und externen Adressen, und darunter die Ingresses mit Hosts, Pfaden und dem Service, zu dem sie führen. Ein Klick auf den Namen zeigt das YAML.

## ConfigMaps & Secrets {#configmaps}

Die Seite listet ConfigMaps und Secrets mit ihren **Schlüsseln**. Die Werte von Secrets zeigt CON10ER nie an. Bei ConfigMaps öffnet ein Klick auf den Namen das YAML mit den Werten.

## Nodes {#nodes}

**Nodes** zeigt die Maschinen des Clusters: ob sie bereit sind, ihre Rollen, die Kubernetes-Version, die interne IP, CPU und Speicher und wie viele Pods darauf laufen. Dafür braucht das Dienstkonto die ClusterRole `con10er-cluster-read`.

## Rechte {#rechte}

Für Kubernetes nutzt CON10ER dieselben Rechte wie für Container, jeweils pro Umgebung:

| Aktion | Recht |
|---|---|
| Seiten ansehen | `container:read` |
| Logs lesen | `container:logs` |
| Terminal | `container:exec` |
| Neu starten | `container:restart` |
| Skalieren, Manifest anwenden | `stack:deploy` |

Was CON10ER im Cluster selbst darf, bestimmt das Dienstkonto. Beides muss passen.
