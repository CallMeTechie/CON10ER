# Härtungs-Checkliste

Diese Liste fasst zusammen, was Betreiber für eine produktive Installation prüfen sollten. Hintergründe und
verbleibende Risiken stehen im [Threat-Model](threat-model.md).

## Netz und TLS

- [ ] CON10ER läuft hinter einem Reverse-Proxy mit HTTPS ([Reverse-Proxy](reverse-proxy.md)); Port 8080 ist nur für
      den Proxy erreichbar.
- [ ] `CON10ER_PUBLIC_URL` ist auf die HTTPS-Adresse gesetzt.
- [ ] `CON10ER_COOKIE_SECURE=true`.
- [ ] `CON10ER_TRUSTED_PROXIES` enthält nur die Adresse bzw. das Netz des Proxys.
- [ ] Die Oberfläche ist nicht unnötig öffentlich (VPN, IP-Freigabe am Proxy). Agenten brauchen nur
      `/agent/v1/`, Git-Hosts nur `/hooks/git/`.
- [ ] Bis zum Anlegen des ersten Administrators ist der Server nicht öffentlich erreichbar (Setup-Token im Log).
- [ ] PostgreSQL außerhalb des Hosts nur mit `sslmode=verify-full`.

## Container und Host

- [ ] Server mit der Konfiguration aus `deploy/docker-compose.yml`: Nicht-Root (`nonroot`, nur die Socket-Gruppe
      zusätzlich), `read_only: true` mit `tmpfs` auf `/tmp`, `no-new-privileges`, `cap_drop: [ALL]`.
- [ ] Images mit fester Version oder Digest, Signatur geprüft ([Release-Verifizierung](release-verifizierung.md)).
- [ ] Agenten mit `CON10ER_CA_FINGERPRINT` registriert (der Befehl aus der Oberfläche enthält ihn).
- [ ] Agenten mit `CON10ER_AGENT_DENY_PRIVILEGED=true`, wo keine privilegierten Container gebraucht werden.
- [ ] `CON10ER_AGENT_HOST_SHELL` nur auf Hosts, wo das Host-Terminal wirklich nötig ist, und dann mit eigenem
      Wartungsbenutzer (`CON10ER_AGENT_HOST_SHELL_USER`) statt `root`.
- [ ] Der Docker-Socket ist nirgends sonst ungeschützt freigegeben (kein `tcp://` ohne TLS).

## Konten und Anmeldung

- [ ] Jeder Administrator hat einen zweiten Faktor; die serverweite 2FA-Pflicht ist eingeschaltet
      (**Einstellungen → Anmeldung**, `local` oder `all`).
- [ ] Mindestens ein lokales Administratorkonto als Notfallzugang (falls OIDC/LDAP ausfällt), mit starkem Passwort
      und zweitem Faktor.
- [ ] Rollen nach dem Prinzip der geringsten Rechte; `host:shell` nur einzeln und je Umgebung gebunden.
- [ ] API-Tokens mit Ablaufdatum und auf die nötigen Berechtigungen beschränkt; Dienstkonten statt persönlicher
      Tokens für Automatisierung.
- [ ] OIDC/LDAP: Gruppen-Zuordnungen geprüft, `allowedGroups` gesetzt, wo nicht alle Verzeichnisbenutzer Zugang
      haben sollen; LDAP nur mit `ldaps://` oder StartTLS und ohne `insecureSkipVerify`.
- [ ] `CON10ER_SESSION_IDLE` und `CON10ER_SESSION_MAX_AGE` an die eigenen Vorgaben angepasst.

## Geheimnisse

- [ ] Der Hauptschlüssel (`secret.key` bzw. `CON10ER_SECRET_KEY`) ist getrennt von den Datenbanksicherungen
      verwahrt ([Datensicherung](datensicherung.md)).
- [ ] Stack-Secrets statt Klartext in Compose-Dateien oder `.env`.
- [ ] Git-SSH-Zugangsdaten mit `knownHosts`; ohne sie wird jeder Host-Schlüssel akzeptiert.
- [ ] Git-Tokens und Deploy-Keys nur lesend.
- [ ] Terminal-Aufzeichnungen (`<DATA_DIR>/recordings`) können Geheimnisse enthalten: Zugriff auf das Datenvolume
      und die Rolle Auditor entsprechend vergeben, alte Aufzeichnungen regelmäßig löschen.

## Ausgehende Verbindungen

- [ ] `CON10ER_*_ALLOW_PRIVATE` nur einschalten, wenn nötig; lieber einzelne Hosts über `CON10ER_*_ALLOW_HOSTS`
      freigeben (Git, Benachrichtigungen, Registries, Identitätsanbieter, Backups).
- [ ] `CON10ER_REGISTRY_PLAIN_HTTP` nur für interne Registries ohne TLS.

## Betrieb und Überwachung

- [ ] Regelmäßige, getestete Sicherung von Datenbank und Datenvolume; Wiederherstellung einmal geprobt.
- [ ] Benachrichtigungen für `auth.lockout`, `agent.disconnected`, `backup.failed`, `job.failed` eingerichtet.
- [ ] Audit-Log-Integrität regelmäßig prüfen (`GET /api/v1/audit/verify`).
- [ ] Container-Healthcheck in die Überwachung eingebunden (`docker inspect … .State.Health.Status`, `/readyz`).
- [ ] Logs zentral gesammelt (JSON-Format, `CON10ER_LOG_FORMAT=json`). Der Server schreibt keine Passwörter, Tokens,
      Cookies oder Abfrage-Parameter ins Log – mit Ausnahme des einmaligen Setup-Tokens vor dem ersten Benutzer.
- [ ] Updates zeitnah einspielen ([Upgrade](upgrade.md)); Server und Agenten auf derselben Version.
- [ ] Schwachstellen-Scans der eigenen Images (`ghcr.io/callmetechie/con10er`) gegen die mitgelieferte SBOM.

## Was CON10ER selbst durchsetzt

Zur Orientierung – diese Punkte brauchen keine Konfiguration:

- Sicherheits-Header: CSP, `X-Frame-Options: DENY`, `X-Content-Type-Options`, `Referrer-Policy: no-referrer`,
  `Cross-Origin-Opener-Policy` und `-Resource-Policy`, HSTS bei HTTPS (`internal/server/middleware.go`).
- Cookies `HttpOnly`, `SameSite=Lax`, `Secure` nach `CON10ER_COOKIE_SECURE`, über HTTPS mit `__Host-`; Sitzungstokens nur als Hash gespeichert.
- CSRF-Schutz über Herkunftsprüfung (`Sec-Fetch-Site`/`Origin`) aller ändernden API-Anfragen; WebSockets prüfen die
  Origin.
- Passwörter mit Argon2id (mindestens 12 Zeichen), Kontosperre nach 5 Fehlversuchen, Ratenbegrenzung für Anmeldung,
  zweiten Faktor, Passwortänderung und Agent-Registrierung, Größenlimit für Anfragen (siehe
  [Konfiguration – Feste Grenzen](konfiguration.md#feste-grenzen)).
- Audit-Log mit Hash-Kette; jede sicherheitsrelevante Aktion wird protokolliert.
- Start mit einem Datenbankschema einer neueren Version wird verweigert.
