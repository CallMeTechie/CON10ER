---
title: Kubernetes
summary: Binde einen Kubernetes-Cluster direkt über seinen API-Server an, mit dem Token eines Dienstkontos oder einer Kubeconfig. Im Cluster läuft dafür nichts von CON10ER.
order: 60
runtimes: [kubernetes]
related: [hosts/kubernetes#kubeconfig, hosts/kubernetes#rechte, kubernetes/workloads, kubernetes/manifeste, zugriff/dienstkonten-und-tokens]
open_in: /hosts/new?type=kubernetes
open_in_label: Host hinzufügen
keywords: [kubernetes, k8s, k3s, cluster, kubeconfig, namespace, dienstkonto, service account, token, rbac, clusterrole, api-server, 6443]
updated: 0.4.0
questions: Wie binde ich einen Kubernetes-Cluster an? | Welche Rechte braucht CON10ER im Cluster? | Warum ist mein Cluster offline?
---

CON10ER spricht direkt mit dem API-Server deines Clusters, so wie `kubectl` es tut. Im Cluster musst du nichts installieren, keinen Agenten und keinen Operator. Du brauchst nur eine Anmeldung: das Token eines Dienstkontos oder eine Kubeconfig.

Danach siehst du links in der Navigation statt Container und Stacks die Seiten **Workloads**, **Pods**, **Services & Ingress**, **ConfigMaps & Secrets** und **Nodes**. Wie du dort arbeitest, steht in [Workloads und Pods](hb:kubernetes/workloads) und [Manifeste anwenden](hb:kubernetes/manifeste).

## Anmeldung am Cluster {#anmeldung}

Du hast zwei Wege:

- **API-Server + Dienstkonto-Token** (empfohlen): Du legst im Cluster ein eigenes Konto nur für CON10ER an und gibst ihm genau die Rechte, die es braucht. So siehst du später im Cluster auch, was CON10ER getan hat.
- **Kubeconfig hochladen**: praktisch, wenn du schon eine Kubeconfig hast. Du wählst danach den Kontext aus. CON10ER nimmt nur Kubeconfigs mit eingebetteten Zugangsdaten an, siehe [Kubeconfig](#kubeconfig).

## API-Server-URL {#api-server}

Das ist die Adresse, unter der `kubectl` deinen Cluster erreicht, zum Beispiel `https://k8s-hel1.example.de:6443`. Du findest sie in deiner Kubeconfig unter `clusters[].cluster.server` oder mit:

```bash Terminal
kubectl config view --minify -o jsonpath='{.clusters[0].cluster.server}'
```

Die URL muss mit `https://` beginnen. CON10ER muss den API-Server über das Netz erreichen können.

## CA-Zertifikat des Clusters {#ca}

Damit CON10ER sicher ist, dass es mit deinem Cluster spricht und nicht mit einem anderen Rechner, prüft es das Zertifikat des API-Servers. Dafür braucht es das CA-Zertifikat des Clusters im PEM-Format (beginnt mit `-----BEGIN CERTIFICATE-----`).

```bash Terminal
kubectl config view --raw --minify \
  -o jsonpath='{.clusters[0].cluster.certificate-authority-data}' | base64 -d
```

Lässt du das Feld leer, prüft CON10ER gegen die bekannten öffentlichen CAs. Das passt nur, wenn dein API-Server ein Zertifikat von einer öffentlichen CA hat. Nach dem Test zeigt CON10ER den Fingerprint der CA und wie lange sie gültig ist.

## Dienstkonto-Token {#token}

Ein Dienstkonto ist ein Benutzer nur für Programme. CON10ER meldet sich damit am Cluster an. Das Token ist sein Passwort. Gib dem Konto nur die Rechte, die CON10ER braucht.

1. Lade auf der Seite **Host hinzufügen** die Datei **con10er-rbac.yaml** herunter und wende sie im Cluster an.
2. Erzeuge ein Token mit einem Jahr Laufzeit.
3. Füge das Token in das Feld **Dienstkonto-Token** ein und klicke auf **Verbindung testen**.

```bash Terminal
kubectl apply -f con10er-rbac.yaml
kubectl -n con10er create token con10er \
  --duration=8760h
```

CON10ER speichert das Token verschlüsselt mit dem Server-Schlüssel (`CON10ER_SECRET_KEY`) und zeigt es nie wieder an.

> [!ACHTUNG]
> Läuft das Token ab, ist der Cluster offline. In der Host-Liste siehst du das Ablaufdatum wie bei Zertifikaten. Erzeuge rechtzeitig ein neues Token, lösche den Cluster und füge ihn mit dem neuen Token wieder hinzu.

## Kubeconfig statt Token verwenden {#kubeconfig}

Statt URL und Token kannst du eine Kubeconfig einfügen oder als Datei laden. CON10ER liest ihre Kontexte und du wählst einen aus. Ohne Auswahl gilt der aktuelle Kontext.

CON10ER nimmt nur Kubeconfigs, die ihre Zugangsdaten selbst enthalten: ein Token oder die Felder `certificate-authority-data`, `client-certificate-data` und `client-key-data`. Verweise auf Dateien, `exec`-Plugins (zum Beispiel für AWS, Google Cloud oder Azure) und `auth-provider` lehnt CON10ER ab, denn der Server würde dafür Programme starten oder Dateien lesen. So bekommst du eine passende Kubeconfig:

```bash Terminal
kubectl config view --raw --minify --flatten > con10er.kubeconfig
```

> [!TIPP]
> Für Cloud-Cluster mit exec-Plugin legst du besser ein [Dienstkonto](#token) an. Das ist auch sicherer, weil CON10ER dann nicht deine persönlichen Rechte bekommt.

## Reichweite {#reichweite}

Hier legst du fest, welche Namespaces CON10ER zeigt und ändern darf.

- **Nur diese Namespaces**: Trage die Namespaces ein oder klicke auf **Namespaces abrufen** und wähle aus der Liste. Das Dienstkonto braucht dann nur Rechte in diesen Namespaces. CON10ER zeigt nichts anderes an und wendet keine Manifeste in andere Namespaces an.
- **Alle Namespaces**: CON10ER sieht den ganzen Cluster. Dafür braucht das Dienstkonto eine ClusterRole mit Rechten in allen Namespaces.

**Namespaces abrufen** funktioniert nur, wenn das Konto Namespaces auflisten darf (`con10er-cluster-read` in der Datei con10er-rbac.yaml). Sonst tippst du die Namen selbst ein.

## Welche Rechte braucht CON10ER? {#rechte}

Die Datei **con10er-rbac.yaml** von der Seite **Host hinzufügen** legt alles an, was CON10ER braucht:

- den Namespace `con10er` mit dem Dienstkonto `con10er`,
- die ClusterRole `con10er-operator`: Pods, Logs, Services, ConfigMaps, Secrets und Workloads lesen, Workloads ändern und skalieren, Objekte anlegen und ändern, `exec` in Pods,
- ein RoleBinding pro Namespace deiner Reichweite (bei allen Namespaces ein ClusterRoleBinding),
- die ClusterRole `con10er-cluster-read`, damit CON10ER Nodes und Namespaces lesen darf,
- ab 0.4 den Namespace `con10er-system` mit der Role `con10er-edge` für den Edge-Agenten von CON10ER Edge (Deployment, Secret, NetworkPolicy, Port-Forward).

Der Verbindungstest prüft in jedem Namespace, ob CON10ER lesen, Deployments ändern, Logs lesen und `exec` nutzen darf. Fehlt etwas, siehst du eine Warnung. Du kannst Rechte weglassen, zum Beispiel `pods/exec`: Dann gibt es eben kein Terminal.

> [!HINWEIS]
> Um die Schlüssel von Secrets anzuzeigen, muss CON10ER Secrets lesen. Die Werte zeigt CON10ER nie an, weder in der Oberfläche noch dem Assistenten.

## Cluster verbinden {#verbinden}

1. Öffne **Hosts** und klicke auf **Host hinzufügen**. [In CON10ER öffnen: Host hinzufügen](app:/hosts/new?type=kubernetes)
2. Wähle unter **1 · Verbindungsart** die Karte **Kubernetes**.
3. Wähle **API-Server + Dienstkonto-Token** und trage URL, CA und Token ein, oder lade eine Kubeconfig.
4. Lege die **Reichweite** fest.
5. Klicke auf **Verbindung testen**. Bei Erfolg zeigt CON10ER die Kubernetes-Version, die Zahl der Nodes und die geprüften Rechte.
6. Gib rechts einen Namen ein, optional Standort und Labels, und klicke auf **Cluster hinzufügen**.

Der Cluster erscheint in der Host-Liste mit dem Badge **Kubernetes**. Wählst du ihn links in der Umgebungsauswahl, zeigt die Navigation die Kubernetes-Seiten.

## Domains für Kubernetes-Services {#domains}

Ab 0.4 bekommen Services Domains über CON10ER Edge. Dafür läuft dann doch etwas von CON10ER im Cluster: der Edge-Agent im Namespace `con10er-system`, ohne Rechte im Cluster und mit einer NetworkPolicy, die nur die Ziele der Routen erlaubt. Wie das funktioniert, steht unter [Plattformen und Eingang](hb:hosts/plattformen#kubernetes).

## Was es bei Kubernetes nicht gibt {#grenzen}

- **Backups** und **Schwachstellen-Scans** gibt es in 0.2.0 nur für Docker und Podman. In der Navigation sind sie bei einem Cluster ausgegraut und mit „nur Docker“ markiert.
- **Host-Statistik und Host-Terminal** gibt es nicht. Nodes siehst du auf der Seite **Nodes**.
- Die Verbindung eines Clusters (Token, Kubeconfig, Reichweite) änderst du, indem du ihn löschst und neu hinzufügst.
