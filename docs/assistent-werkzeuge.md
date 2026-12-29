# Werkzeuge des KI-Assistenten

Diese Datei wird aus dem Code erzeugt (`UPDATE_TOOL_DOC=1 go test ./internal/server -run TestToolInventory`).
Der Test schlägt fehl, sobald eine Operation der REST-API (`api/openapi.yaml`) weder von einem Werkzeug
abgedeckt noch hier mit Grund ausgeschlossen ist.

Der eingebaute Chat und MCP-Clients (Claude Code, Codex …) nutzen denselben Katalog. Jedes Werkzeug ruft die
Operation der API mit den Rechten des Aufrufers auf; Rechteprüfung, Schutzregeln, Validierung und Audit sind
also genau die der API.

## Regeln

- **Lesen** läuft sofort. **Ändern** führt nichts aus, sondern wird ein Schritt eines Plans (Freigabe-Anfrage);
  er läuft erst, wenn Menschen ihn freigeben – mit Wartungsfenstern, Tageslimit, Backup vor Änderungen und
  Healthcheck nach Deploys wie bisher. Stufe „kritisch“ braucht nach den Standardregeln zwei Freigaben.
- **Risiko** im Plan: niedrig, mittel, hoch, kritisch – und **DU** für Schritte, die ein Mensch erledigt.
- **Schritte für Menschen (DU)**: `human_step` mit kind `manual` (Anweisung und Link in die Oberfläche),
  `host_key` (Host-Schlüssel abrufen und Fingerprint bestätigen) oder `secret` (geheimen Wert eintragen). Der Plan
  hält dort an (Status `waiting`) und läuft weiter, wenn die Person den Schritt erledigt oder CON10ER ihn als erledigt
  erkennt (z. B. Agent verbunden). Werkzeuge fügen solche Schritte selbst ein: `backup_target_create` für SFTP
  (Host-Schlüssel vorher, öffentlichen Schlüssel eintragen danach, restic-Passwort vorher), `environment_create` für
  Agent-Hosts (Agent-Befehl ausführen). Freigegeben wird wie bisher ein Anfang des Plans.
- **Secrets**: Werte in Werkzeug-Argumenten werden im Plan versiegelt, nie zurückgegeben, nie geloggt und in Plänen
  und Audit geschwärzt. Besser trägt ein Mensch sie in einem DU-Schritt ein (`"$step:N"`), dann sieht das
  Modell sie nie. `"$result:N"` übernimmt die ID, die ein früherer Schritt anlegt.
- **Benutzer, Gruppen, Rollen**: lesen ja; ändern nur Benutzer (ohne Passwort und MFA), Gruppen, Mitgliedschaften
  und Rollen-Zuweisungen, jeweils kritisch und nie für das eigene Konto oder eine eigene Gruppe – der Assistent
  hebt seine eigenen Rechte nie an. Rollen-Definitionen, Dienstkonten, Tokens, Anmeldung und die Regeln des
  Assistenten selbst bleiben Menschen vorbehalten.
- **Laufzeiten**: Docker und Podman (Socket, Agent, Docker-TCP mit TLS) über dieselben Werkzeuge; Werkzeuge
  weiterer Laufzeiten (Swarm, Kubernetes) kommen mit ihren Operationen in denselben Katalog.

## Operationen

### access

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `removeGroupMember` | `DELETE /groups/{groupId}/members/{userId}` | `group_member_remove` | Freigabe | mittel | Mitglied entfernen |
| `addGroupMember` | `PUT /groups/{groupId}/members/{userId}` | `group_member_add` | Freigabe (kritisch) | hoch | Mitglied hinzufügen |
| `deleteGroup` | `DELETE /groups/{groupId}` | `group_delete` | Freigabe (kritisch) | hoch | Gruppe löschen |
| `getGroup` | `GET /groups/{groupId}` | `get_group` | lesen (automatisch) | – | Gruppe |
| `updateGroup` | `PATCH /groups/{groupId}` | `group_update` | Freigabe | niedrig | Gruppe ändern |
| `listGroups` | `GET /groups` | `list_groups` | lesen (automatisch) | – | Gruppen |
| `createGroup` | `POST /groups` | `group_create` | Freigabe | niedrig | Gruppe anlegen |
| `listPermissions` | `GET /permissions` | `list_permissions` | lesen (automatisch) | – | Rechte |
| `deleteRoleBinding` | `DELETE /role-bindings/{bindingId}` | `role_binding_delete` | Freigabe (kritisch) | hoch | Rollen-Zuweisung entfernen |
| `listRoleBindings` | `GET /role-bindings` | `list_role_bindings` | lesen (automatisch) | – | Rollen-Zuweisungen |
| `createRoleBinding` | `POST /role-bindings` | `role_binding_create` | Freigabe (kritisch) | kritisch | Rolle zuweisen |
| `deleteRole` | `DELETE /roles/{roleName}` | – | ausgeschlossen | – | Rollen definieren die Rechte aller: nur Menschen |
| `getRole` | `GET /roles/{roleName}` | `get_role` | lesen (automatisch) | – | Rolle |
| `updateRole` | `PATCH /roles/{roleName}` | – | ausgeschlossen | – | Rollen definieren die Rechte aller (auch des Assistenten): nur Menschen |
| `listRoles` | `GET /roles` | `list_roles` | lesen (automatisch) | – | Rollen |
| `createRole` | `POST /roles` | – | ausgeschlossen | – | Rollen definieren die Rechte aller (auch des Assistenten): nur Menschen |

### approvals

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `getApprovalSummary` | `GET /approvals/summary` | – | ausgeschlossen | – | Zähler der Glocke für die Oberfläche; list_approvals liefert die Anfragen |
| `approveApproval` | `POST /approvals/{approvalId}/approve` | – | ausgeschlossen | – | Freigeben dürfen nur Menschen |
| `cancelApproval` | `POST /approvals/{approvalId}/cancel` | – | ausgeschlossen | – | Zurückziehen in der Oberfläche; der Assistent schlägt stattdessen einen neuen Plan vor |
| `pauseApproval` | `POST /approvals/{approvalId}/pause` | – | ausgeschlossen | – | Anhalten nach einem Schritt entscheidet der Mensch, der zusieht |
| `rejectApproval` | `POST /approvals/{approvalId}/reject` | – | ausgeschlossen | – | Ablehnen dürfen nur Menschen |
| `rescheduleApproval` | `POST /approvals/{approvalId}/reschedule` | – | ausgeschlossen | – | Den Zeitpunkt wählen die Menschen, die freigeben |
| `completeApprovalStep` | `POST /approvals/{approvalId}/steps/{stepNumber}/complete` | – | ausgeschlossen | – | Schritte für Menschen (DU) erledigen nur Menschen |
| `revealApprovalSecret` | `POST /approvals/{approvalId}/steps/{step}/secret` | – | ausgeschlossen | – | Secret-Werte erreichen nie ein Modell |
| `undoApproval` | `POST /approvals/{approvalId}/undo` | – | ausgeschlossen | – | Rückgängig macht der Mensch mit einem Klick; der Assistent schlägt sonst einen neuen Plan vor |
| `getApproval` | `GET /approvals/{approvalId}` | `get_approval` | lesen (automatisch) | – | Status einer Freigabe |
| `listApprovals` | `GET /approvals` | `list_approvals` | lesen (automatisch) | – | Freigabe-Anfragen |
| `createApproval` | `POST /approvals` | `propose_plan` | Freigabe | mittel | Plan vorschlagen |

### apps

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `refreshAppCatalogSource` | `POST /app-catalogs/{sourceId}/refresh` | `app_catalog_source_refresh` | Freigabe | niedrig | App-Katalog neu lesen |
| `deleteAppCatalogSource` | `DELETE /app-catalogs/{sourceId}` | `app_catalog_source_delete` | Freigabe | mittel | App-Katalog entfernen |
| `updateAppCatalogSource` | `PUT /app-catalogs/{sourceId}` | `app_catalog_source_update` | Freigabe | mittel | App-Katalog ändern |
| `listAppCatalogSources` | `GET /app-catalogs` | `app_catalog_source_list` | lesen (automatisch) | – | App-Kataloge |
| `createAppCatalogSource` | `POST /app-catalogs` | `app_catalog_source_create` | Freigabe | mittel | App-Katalog aus Git hinzufügen |
| `listAppUpdates` | `GET /app-updates` | `app_update_check` | lesen (automatisch) | – | Neue Vorlagen-Versionen |
| `installApp` | `POST /apps/{appId}/install` | `app_install`, `app_publish` | Freigabe | mittel | App installieren; App unter einer Domain bereitstellen |
| `getAppLogo` | `GET /apps/{appId}/logo` | – | ausgeschlossen | – | Logo einer App-Vorlage: Bilddatei für die Oberfläche |
| `previewAppInstall` | `POST /apps/{appId}/preview` | `app_install_preview` | lesen (automatisch) | – | Installation vorab prüfen |
| `getApp` | `GET /apps/{appId}` | `app_get` | lesen (automatisch) | – | App-Vorlage |
| `listApps` | `GET /apps` | `app_catalog_list` | lesen (automatisch) | – | App-Katalog |
| `updateStackApp` | `POST /stacks/{stackId}/app/update` | `app_update_apply` | Freigabe | mittel | Neue Vorlagen-Version übernehmen |
| `getStackApp` | `GET /stacks/{stackId}/app` | `app_stack_get` | lesen (automatisch) | – | Vorlage eines Stacks |
| `finishStackSetup` | `POST /stacks/{stackId}/entry/setup` | `stack_setup_finish` | Freigabe | hoch | Ersteinrichtung einer App abschließen |
| `getStackEntry` | `GET /stacks/{stackId}/entry` | `stack_entry_get` | lesen (automatisch) | – | Adresse eines Stacks |

### assistant

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `updateApprovalRule` | `PUT /approval-rules/{rule}` | – | ausgeschlossen | – | Vier-Augen-Regeln begrenzen auch den Assistenten: nur Menschen ändern sie |
| `listApprovalRules` | `GET /approval-rules` | `list_approval_rules` | lesen (automatisch) | – | Vier-Augen-Regeln |
| `listAssistantProgramAccess` | `GET /assistant/access` | – | ausgeschlossen | – | Zugänge des Assistenten verwalten nur Menschen |
| `createAssistantProgramAccess` | `POST /assistant/access` | – | ausgeschlossen | – | Zugänge des Assistenten legen nur Menschen an |
| `listAssistantActivity` | `GET /assistant/activity` | `list_assistant_activity` | lesen (automatisch) | – | Aktivität des Assistenten |
| `getAssistantAutonomy` | `GET /assistant/autonomy` | – | ausgeschlossen | – | Wie selbständig der Assistent arbeitet, bestimmt der Mensch; dem Chat sagt es CON10ER selbst |
| `updateAssistantAutonomy` | `PUT /assistant/autonomy` | – | ausgeschlossen | – | Der Assistent ändert seine eigene Stufe nie; das macht nur ein Mensch in seiner Sitzung |
| `sendChatMessage` | `POST /assistant/conversations/{conversationId}/messages` | – | ausgeschlossen | – | Chat-Verläufe: der Chat ist der Assistent |
| `listConversationVault` | `GET /assistant/conversations/{conversationId}/vault` | – | ausgeschlossen | – | Chat-Verläufe: Tresor-Zugänge eines Gesprächs zeigt die Oberfläche |
| `deleteConversation` | `DELETE /assistant/conversations/{conversationId}` | – | ausgeschlossen | – | Chat-Verläufe: der Chat ist der Assistent |
| `getConversation` | `GET /assistant/conversations/{conversationId}` | – | ausgeschlossen | – | Chat-Verläufe: der Chat ist der Assistent |
| `listConversations` | `GET /assistant/conversations` | – | ausgeschlossen | – | Chat-Verläufe: der Chat ist der Assistent |
| `createConversation` | `POST /assistant/conversations` | – | ausgeschlossen | – | Chat-Verläufe: der Chat ist der Assistent |
| `setAssistantEnabled` | `PUT /assistant/enabled` | – | ausgeschlossen | – | Der Not-Aus gehört den Menschen |
| `listAssistantModels` | `POST /assistant/models` | – | ausgeschlossen | – | Modellauswahl des Chats gehört zu den Einstellungen: nur Menschen |
| `listAssistantTenantModels` | `POST /assistant/provider/models` | – | ausgeschlossen | – | Modellauswahl des eigenen Anbieters gehört zu den Einstellungen: nur Menschen |
| `testAssistantTenantProvider` | `POST /assistant/provider/test` | – | ausgeschlossen | – | Verbindungstest des eigenen Anbieters: nur Menschen |
| `getAssistantTenantProvider` | `GET /assistant/provider` | – | ausgeschlossen | – | Anbieter-Zugang des Mandanten: nur Menschen |
| `updateAssistantTenantProvider` | `PUT /assistant/provider` | – | ausgeschlossen | – | Eigener Anbieter-Schlüssel des Mandanten: nur Menschen |
| `getAssistantRules` | `GET /assistant/rules` | – | ausgeschlossen | – | Regeln des Assistenten: Werte über get_assistant_usage |
| `updateAssistantRules` | `PUT /assistant/rules` | – | ausgeschlossen | – | Regeln des Assistenten (Tageslimit, Backup vor Änderungen): der Assistent ändert seine Grenzen nie |
| `getAssistantSettings` | `GET /assistant/settings` | – | ausgeschlossen | – | Einstellungen des Assistenten (Anbieter, Schlüssel): nur Menschen |
| `updateAssistantSettings` | `PUT /assistant/settings` | – | ausgeschlossen | – | Einstellungen des Assistenten: der Assistent ändert seine eigenen Grenzen nie |
| `getAssistantSharing` | `GET /assistant/sharing` | – | ausgeschlossen | – | Anbieter-Zugang und Kosten des Betreibers: nur Menschen (0.8.0) |
| `updateAssistantSharing` | `PUT /assistant/sharing` | – | ausgeschlossen | – | Freigabe des Anbieter-Zugangs und Limits: der Assistent ändert seine eigenen Grenzen nie |
| `getAssistantStatus` | `GET /assistant/status` | `get_assistant_status` | lesen (automatisch) | – | Status des Assistenten |
| `listAssistantTools` | `GET /assistant/tools` | – | ausgeschlossen | – | Der Werkzeugkatalog selbst (MCP: tools/list) |
| `getAssistantUsage` | `GET /assistant/usage` | `get_assistant_usage` | lesen (automatisch) | – | Tageslimit und Sicherheitsnetze |
| `deleteMaintenanceWindow` | `DELETE /assistant/windows/{windowId}` | – | ausgeschlossen | – | Wartungsfenster begrenzen den Assistenten: nur Menschen |
| `updateMaintenanceWindow` | `PUT /assistant/windows/{windowId}` | – | ausgeschlossen | – | Wartungsfenster begrenzen den Assistenten: nur Menschen |
| `listMaintenanceWindows` | `GET /assistant/windows` | `list_maintenance_windows` | lesen (automatisch) | – | Wartungsfenster |
| `createMaintenanceWindow` | `POST /assistant/windows` | – | ausgeschlossen | – | Wartungsfenster begrenzen den Assistenten: nur Menschen |

### audit

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `exportAuditEvents` | `GET /audit/export` | – | ausgeschlossen | – | Datei für Menschen; der Assistent liest das Audit-Log seitenweise (list_audit_events) |
| `eraseAuditPersonal` | `POST /audit/personal/erase` | – | ausgeschlossen | – | Persönliche Daten im Audit-Log löscht nur ein Mensch, endgültig |
| `updateAuditRetention` | `PUT /audit/personal/retention` | – | ausgeschlossen | – | Die Frist für persönliche Daten im Audit-Log legt nur ein Mensch beim Betreiber fest |
| `getAuditPersonal` | `GET /audit/personal` | – | ausgeschlossen | – | Persönliche Daten im Audit-Log verwaltet nur ein Mensch |
| `revealAuditPersonal` | `POST /audit/reveal` | – | ausgeschlossen | – | Namen und Adressen im Audit-Log deckt nur ein Mensch auf; der Assistent sieht sie nie in voller Länge |
| `verifyAuditLog` | `GET /audit/verify` | `verify_audit_log` | lesen (automatisch) | – | Audit-Log prüfen |
| `listAuditEvents` | `GET /audit` | `list_audit_events` | lesen (automatisch) | – | Audit-Log |
| `getTerminalRecording` | `GET /terminal-sessions/{sessionId}/recording` | – | ausgeschlossen | – | Terminal-Aufzeichnungen können eingetippte Secrets enthalten |
| `listTerminalSessions` | `GET /terminal-sessions` | `list_terminal_sessions` | lesen (automatisch) | – | Terminal-Sitzungen |

### auth

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `dismissEmailLoginNotice` | `DELETE /auth/email-login/notice` | – | ausgeschlossen | – | Persönlicher Hinweis eines Menschen nach dem Update |
| `getEmailLoginReport` | `GET /auth/email-login` | – | ausgeschlossen | – | Anmeldung mit E-Mail: der Bericht nennt Adressen, die der Assistent nicht sieht |
| `confirmEmail` | `POST /auth/email/confirm` | – | ausgeschlossen | – | Bestätigungslink aus einer E-Mail: nur im Browser eines Menschen |
| `revertEmailChange` | `POST /auth/email/revert` | – | ausgeschlossen | – | „Das war ich nicht“-Link aus der E-Mail eines Menschen |
| `ldapLogin` | `POST /auth/ldap/{providerId}/login` | – | ausgeschlossen | – | Anmeldung (Verzeichnis): nur Menschen |
| `completeLogin` | `POST /auth/login/mfa` | – | ausgeschlossen | – | Anmeldung (zweiter Faktor): nur Menschen |
| `getPendingLogin` | `GET /auth/login/pending` | – | ausgeschlossen | – | Anmeldung: nur Menschen |
| `beginLoginWebAuthn` | `POST /auth/login/webauthn/options` | – | ausgeschlossen | – | Anmeldung (Passkey): nur Menschen |
| `login` | `POST /auth/login` | – | ausgeschlossen | – | Anmeldung: nur Menschen |
| `logout` | `POST /auth/logout` | – | ausgeschlossen | – | Sitzung: nur Menschen |
| `deleteMyAvatar` | `DELETE /auth/me/avatar` | – | ausgeschlossen | – | Profilbild: nur der Mensch selbst |
| `setMyAvatar` | `PUT /auth/me/avatar` | – | ausgeschlossen | – | Profilbild lädt der Mensch selbst hoch |
| `cancelMyEmailChange` | `DELETE /auth/me/email/pending` | – | ausgeschlossen | – | E-Mail-Adresse: nur der Mensch selbst |
| `resendMyEmailConfirmation` | `POST /auth/me/email/resend` | – | ausgeschlossen | – | E-Mail-Bestätigung: nur der Mensch selbst |
| `changeMyEmail` | `PUT /auth/me/email` | – | ausgeschlossen | – | E-Mail-Adresse: nur der Mensch selbst, mit Passwort |
| `markMyNoticesRead` | `POST /auth/me/notices/read` | – | ausgeschlossen | – | Persönliche Hinweise im Eingang eines Menschen |
| `listMyNotices` | `GET /auth/me/notices` | – | ausgeschlossen | – | Persönliche Hinweise im Eingang eines Menschen |
| `changeOwnPassword` | `PUT /auth/me/password` | – | ausgeschlossen | – | Eigenes Passwort: nur der Mensch selbst |
| `getMyProfile` | `GET /auth/me/profile` | `get_my_account` | lesen (automatisch) | – | Eigenes Profil |
| `updateMyProfile` | `PATCH /auth/me/profile` | – | ausgeschlossen | – | Eigenes Profil ändert nur der Mensch selbst (Einstellungen › Persönlich) |
| `getMe` | `GET /auth/me` | `get_me` | lesen (automatisch) | – | Eigenes Konto und Rechte |
| `regenerateRecoveryCodes` | `POST /auth/mfa/recovery-codes` | – | ausgeschlossen | – | MFA-Wiederherstellungscodes sind Secrets |
| `confirmTotp` | `POST /auth/mfa/totp/confirm` | – | ausgeschlossen | – | MFA-Einrichtung: nur der Mensch selbst |
| `disableTotp` | `POST /auth/mfa/totp/disable` | – | ausgeschlossen | – | MFA: nur der Mensch selbst |
| `beginTotp` | `POST /auth/mfa/totp` | – | ausgeschlossen | – | MFA-Einrichtung: nur der Mensch selbst |
| `stepUpMfa` | `POST /auth/mfa/verify` | – | ausgeschlossen | – | Zweiter Faktor: nur Menschen |
| `beginStepUpWebAuthn` | `POST /auth/mfa/webauthn/options` | – | ausgeschlossen | – | Zweiter Faktor: nur Menschen |
| `getMfaStatus` | `GET /auth/mfa` | – | ausgeschlossen | – | Zweiter Faktor: gehört zum eigenen Konto eines Menschen |
| `passkeyLogin` | `POST /auth/passkey/login` | – | ausgeschlossen | – | Anmeldung (Passkey): nur Menschen |
| `beginPasskeyLogin` | `POST /auth/passkey/options` | – | ausgeschlossen | – | Anmeldung (Passkey): nur Menschen |
| `forgotPassword` | `POST /auth/password/forgot` | – | ausgeschlossen | – | Passwort vergessen: nur im Browser eines Menschen |
| `resetPassword` | `POST /auth/password/reset` | – | ausgeschlossen | – | Passwort-Link aus einer E-Mail: nur im Browser eines Menschen |
| `listLoginProviders` | `GET /auth/providers` | – | ausgeschlossen | – | Anmeldeseite: nur Menschen |
| `revokeOwnSession` | `DELETE /auth/sessions/{sessionId}` | – | ausgeschlossen | – | Eigene Sitzungen: nur der Mensch selbst |
| `listOwnSessions` | `GET /auth/sessions` | – | ausgeschlossen | – | Eigene Sitzungen: nur der Mensch selbst |
| `setup` | `POST /auth/setup` | – | ausgeschlossen | – | Ersteinrichtung: nur ein Mensch |
| `getAuthStatus` | `GET /auth/status` | – | ausgeschlossen | – | Anmeldung und Sitzung: nur im Browser eines Menschen |
| `beginWebAuthnRegistration` | `POST /auth/webauthn/credentials/options` | – | ausgeschlossen | – | Passkeys: nur der Mensch selbst |
| `deleteWebAuthnCredential` | `DELETE /auth/webauthn/credentials/{credentialId}` | – | ausgeschlossen | – | Passkeys: nur der Mensch selbst |
| `renameWebAuthnCredential` | `PATCH /auth/webauthn/credentials/{credentialId}` | – | ausgeschlossen | – | Passkeys: nur der Mensch selbst |
| `listWebAuthnCredentials` | `GET /auth/webauthn/credentials` | – | ausgeschlossen | – | Passkeys: gehören zum eigenen Konto eines Menschen |
| `registerWebAuthnCredential` | `POST /auth/webauthn/credentials` | – | ausgeschlossen | – | Passkeys: nur der Mensch selbst |

### backups

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `listBackupBindMounts` | `GET /backup-bind-mounts` | `list_backup_bind_mounts` | lesen (automatisch) | – | Bind-Mounts eines Stacks |
| `getBackupOverview` | `GET /backup-overview` | `get_backup_overview` | lesen (automatisch) | – | Backups im Überblick |
| `runBackupPolicy` | `POST /backup-policies/{policyId}/run` | `backup_run` | Freigabe | niedrig | Backup starten |
| `deleteBackupPolicy` | `DELETE /backup-policies/{policyId}` | `backup_policy_delete` | Freigabe (kritisch) | hoch | Backup-Richtlinie löschen |
| `getBackupPolicy` | `GET /backup-policies/{policyId}` | `get_backup_policy` | lesen (automatisch) | – | Backup-Richtlinie |
| `updateBackupPolicy` | `PUT /backup-policies/{policyId}` | `backup_policy_update` | Freigabe | mittel | Backup-Richtlinie ändern |
| `listBackupPolicies` | `GET /backup-policies` | `list_backup_policies` | lesen (automatisch) | – | Backup-Status |
| `createBackupPolicy` | `POST /backup-policies` | `backup_policy_create` | Freigabe | mittel | Backup-Richtlinie anlegen |
| `scanBackupHostKey` | `POST /backup-repositories/host-key` | `scan_backup_host_key` | lesen (automatisch) | – | Host-Schlüssel abrufen |
| `generateBackupSSHKey` | `POST /backup-repositories/ssh-key` | – | ausgeschlossen | – | Teil von backup_target_create (der Schlüssel entsteht im Server, nie beim Modell) |
| `testBackupRepositoryConfig` | `POST /backup-repositories/test-config` | – | ausgeschlossen | – | Test mit eingegebenen Secrets gehört ins Formular; gespeicherte Ziele testet backup_target_test |
| `checkBackupRepository` | `POST /backup-repositories/{repositoryId}/check` | `backup_target_check` | Freigabe | niedrig | Repository prüfen |
| `initBackupRepository` | `POST /backup-repositories/{repositoryId}/init` | `backup_target_init` | Freigabe | mittel | restic-Repository initialisieren |
| `pruneBackupRepository` | `POST /backup-repositories/{repositoryId}/prune` | `backup_target_prune` | Freigabe (kritisch) | hoch | Repository aufräumen |
| `refreshBackupSnapshots` | `POST /backup-repositories/{repositoryId}/snapshots/refresh` | `refresh_backup_snapshots` | lesen (automatisch) | – | Snapshots neu einlesen |
| `getBackupDatabaseRestore` | `GET /backup-repositories/{repositoryId}/snapshots/{snapshotId}/database-restore` | `get_database_restore_instructions` | lesen (automatisch) | – | Anleitung: CON10ER-Datenbank wiederherstellen |
| `browseBackupSnapshot` | `GET /backup-repositories/{repositoryId}/snapshots/{snapshotId}/ls` | `browse_backup_snapshot` | lesen (automatisch) | – | Snapshot durchsuchen |
| `restoreBackupSnapshot` | `POST /backup-repositories/{repositoryId}/snapshots/{snapshotId}/restore` | `backup_restore` | Freigabe (kritisch) | kritisch | Snapshot wiederherstellen |
| `listBackupSnapshots` | `GET /backup-repositories/{repositoryId}/snapshots` | `list_backup_snapshots` | lesen (automatisch) | – | Snapshots |
| `getBackupRepositoryStats` | `GET /backup-repositories/{repositoryId}/stats` | `get_backup_target_stats` | lesen (automatisch) | – | Größe des Repositorys |
| `testBackupRepository` | `POST /backup-repositories/{repositoryId}/test` | `backup_target_test` | lesen (automatisch) | – | Backup-Ziel testen |
| `refreshBackupUsage` | `POST /backup-repositories/{repositoryId}/usage` | `backup_target_usage` | Freigabe | niedrig | Belegung messen |
| `deleteBackupRepository` | `DELETE /backup-repositories/{repositoryId}` | `backup_target_delete` | Freigabe (kritisch) | hoch | Backup-Ziel vergessen |
| `getBackupRepository` | `GET /backup-repositories/{repositoryId}` | `get_backup_target` | lesen (automatisch) | – | Backup-Ziel |
| `updateBackupRepository` | `PUT /backup-repositories/{repositoryId}` | `backup_target_update` | Freigabe | mittel | Backup-Ziel ändern |
| `listBackupRepositories` | `GET /backup-repositories` | `list_backup_targets` | lesen (automatisch) | – | Backup-Ziele |
| `createBackupRepository` | `POST /backup-repositories` | `backup_target_create` | Freigabe | mittel | Backup-Ziel anlegen |

### cloud

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `getCloudAppDomain` | `GET /cloud/app-domain` | – | ausgeschlossen | – | App-Domain und ihr Wildcard-Zertifikat richtet nur ein Mensch beim Betreiber ein |
| `cloudEmailAvailable` | `GET /cloud/email-available` | – | ausgeschlossen | – | Verrät, ob eine Adresse ein Konto hat – nur für die Bestellung im Shop |
| `checkCloudHost` | `GET /cloud/hosts/check` | – | ausgeschlossen | – | Die Hosts von CON10ER Cloud verwaltet nur ein Mensch beim Betreiber |
| `listCloudHostStacks` | `GET /cloud/hosts/{envId}/stacks` | – | ausgeschlossen | – | Umzüge zwischen Cloud-Hosts startet und beendet nur ein Mensch beim Betreiber |
| `removeCloudHost` | `DELETE /cloud/hosts/{envId}` | – | ausgeschlossen | – | Die Hosts von CON10ER Cloud verwaltet nur ein Mensch beim Betreiber |
| `updateCloudHost` | `PATCH /cloud/hosts/{envId}` | – | ausgeschlossen | – | Die Hosts von CON10ER Cloud verwaltet nur ein Mensch beim Betreiber |
| `listCloudHosts` | `GET /cloud/hosts` | – | ausgeschlossen | – | Die Hosts von CON10ER Cloud verwaltet nur ein Mensch beim Betreiber |
| `addCloudHost` | `POST /cloud/hosts` | – | ausgeschlossen | – | Die Hosts von CON10ER Cloud verwaltet nur ein Mensch beim Betreiber |
| `deleteCloudLeftover` | `DELETE /cloud/leftovers/{leftoverId}` | – | ausgeschlossen | – | Alte Daten von Kunden löscht nur ein Mensch beim Betreiber |
| `cancelCloudMove` | `POST /cloud/moves/{moveId}/cancel` | – | ausgeschlossen | – | Umzüge zwischen Cloud-Hosts startet und beendet nur ein Mensch beim Betreiber |
| `listCloudMoves` | `GET /cloud/moves` | – | ausgeschlossen | – | Umzüge zwischen Cloud-Hosts startet und beendet nur ein Mensch beim Betreiber |
| `startCloudMove` | `POST /cloud/moves` | – | ausgeschlossen | – | Umzüge zwischen Cloud-Hosts startet und beendet nur ein Mensch beim Betreiber |
| `getCloudSettings` | `GET /cloud/settings` | – | ausgeschlossen | – | Obergrenzen, App-Domain und Backup-Ziel legt nur ein Mensch beim Betreiber fest |
| `updateCloudSettings` | `PUT /cloud/settings` | – | ausgeschlossen | – | Obergrenzen, App-Domain und Backup-Ziel legt nur ein Mensch beim Betreiber fest |
| `disconnectCloudShop` | `POST /cloud/shop-link/disconnect` | – | ausgeschlossen | – | Den Shop trennt nur ein Mensch mit frischer Bestätigung, nie ein Assistent |
| `rotateCloudShopToken` | `POST /cloud/shop-link/rotate` | – | ausgeschlossen | – | Das Token des Shops erneuert nur ein Mensch mit frischer Bestätigung, nie ein Assistent |
| `getCloudShopLink` | `GET /cloud/shop-link` | – | ausgeschlossen | – | Den Zugang des Shops verwaltet nur ein Mensch in seiner Anmeldesitzung |
| `connectCloudShop` | `POST /cloud/shop-link` | – | ausgeschlossen | – | Den Shop verbindet nur ein Mensch mit frischer Bestätigung, nie ein Assistent |
| `cloudSlugAvailable` | `GET /cloud/slug-available` | – | ausgeschlossen | – | Nur für die Bestellung im Shop |
| `resendCloudInvitation` | `POST /cloud/tenants/{tenantId}/invitation` | – | ausgeschlossen | – | Einladungen an Kunden verschickt nur der Shop oder ein Mensch beim Betreiber |
| `deleteCloudTenant` | `DELETE /cloud/tenants/{tenantId}` | – | ausgeschlossen | – | Einen Kunden mit allen Daten löscht nur der Shop, der Ablauf der Frist oder ein Mensch |
| `getCloudTenant` | `GET /cloud/tenants/{tenantId}` | – | ausgeschlossen | – | Cloud-Kunden verwaltet der Shop über sein Dienstkonto oder der Betreiber im Browser |
| `updateCloudTenant` | `PATCH /cloud/tenants/{tenantId}` | – | ausgeschlossen | – | Plan, Limits und Sperre eines Kunden ändert nur der Shop oder ein Mensch beim Betreiber |
| `listCloudTenants` | `GET /cloud/tenants` | – | ausgeschlossen | – | Cloud-Kunden verwaltet der Shop über sein Dienstkonto oder der Betreiber im Browser |
| `createCloudTenant` | `POST /cloud/tenants` | – | ausgeschlossen | – | Cloud-Mandanten legt nur der Shop nach einer Bestellung an |
| `cloudAddressAvailable` | `GET /cloud/workspace/address-available` | – | ausgeschlossen | – | Die Adresse wählt der Server beim Anlegen selbst; die Prüfung braucht nur das Formular |
| `listCloudSsoMappings` | `GET /cloud/workspace/sso/{providerId}/group-mappings` | – | ausgeschlossen | – | Gruppen-Zuordnungen der Firmenanmeldung: nur Menschen |
| `replaceCloudSsoMappings` | `PUT /cloud/workspace/sso/{providerId}/group-mappings` | – | ausgeschlossen | – | Gruppen-Zuordnungen vergeben Rollen bei der Anmeldung: nur Menschen |
| `testCloudSsoProvider` | `POST /cloud/workspace/sso/{providerId}/test` | – | ausgeschlossen | – | Verbindungstest der Firmenanmeldung gehört zur Einrichtung: nur Menschen |
| `deleteCloudSsoProvider` | `DELETE /cloud/workspace/sso/{providerId}` | – | ausgeschlossen | – | Firmenanmeldung steuert die Anmeldung: nur Menschen |
| `getCloudSsoProvider` | `GET /cloud/workspace/sso/{providerId}` | – | ausgeschlossen | – | Firmenanmeldung des Cloud-Mandanten steuert die Anmeldung: nur Menschen |
| `updateCloudSsoProvider` | `PUT /cloud/workspace/sso/{providerId}` | – | ausgeschlossen | – | Firmenanmeldung steuert die Anmeldung und enthält Secrets: nur Menschen |
| `getCloudSso` | `GET /cloud/workspace/sso` | – | ausgeschlossen | – | Firmenanmeldung des Cloud-Mandanten steuert die Anmeldung: nur Menschen |
| `createCloudSsoProvider` | `POST /cloud/workspace/sso` | – | ausgeschlossen | – | Firmenanmeldung steuert die Anmeldung und enthält Secrets: nur Menschen |
| `getCloudWorkspace` | `GET /cloud/workspace` | – | ausgeschlossen | – | Plan und Nutzung zeigt die Oberfläche; Limits meldet jede abgelehnte Änderung selbst |
| `restoreCloudStackBackup` | `POST /stacks/{stackId}/cloud-backups/{backupId}/restore` | – | ausgeschlossen | – | Überschreibt Daten eines Stacks; das löst nur ein Mensch aus |
| `listCloudStackBackups` | `GET /stacks/{stackId}/cloud-backups` | – | ausgeschlossen | – | Gehört zum Zurücksetzen eines Stacks, das nur ein Mensch auslöst |

### containers

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `listContainerStats` | `GET /environments/{envId}/container-stats` | `list_container_stats` | lesen (automatisch) | – | Container-Auslastung |
| `containerAction` | `POST /environments/{envId}/containers/{containerId}/actions/{action}` | `container_kill`, `container_pause`, `container_restart`, `container_start`, `container_stop`, `container_unpause` | Freigabe | mittel | Container hart beenden; Container pausieren; Container neu starten; Container starten; Container stoppen; Container fortsetzen |
| `inspectContainer` | `GET /environments/{envId}/containers/{containerId}/inspect` | – | ausgeschlossen | – | Rohdaten mit Werten von Umgebungsvariablen; get_container liefert Details ohne Werte |
| `getContainerLogs` | `GET /environments/{envId}/containers/{containerId}/logs` | `get_container_logs` | lesen (automatisch) | – | Container-Logs |
| `removeContainer` | `DELETE /environments/{envId}/containers/{containerId}` | `container_remove` | Freigabe (kritisch) | hoch | Container entfernen |
| `getContainer` | `GET /environments/{envId}/containers/{containerId}` | `get_container` | lesen (automatisch) | – | Container-Details |
| `listContainers` | `GET /environments/{envId}/containers` | `list_containers` | lesen (automatisch) | – | Container auflisten |

### dns

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `takeOverDNSZones` | `POST /dns/access/zones/take-over` | – | ausgeschlossen | – | Mit einem Zugang mehrere Zonen übernehmen macht nur ein Mensch in der Oberfläche |
| `listDNSAccessZones` | `POST /dns/access/zones` | – | ausgeschlossen | – | Den Zugang zum DNS-Anbieter gibt nur ein Mensch ein; vorhandene Zonen zeigt dns_zone_list |
| `lookupDNS` | `POST /dns/lookups` | `dns_check` | lesen (automatisch) | – | DNS live prüfen |
| `getDNSServer` | `GET /dns/server` | `dns_server_status` | lesen (automatisch) | – | Status des DNS-Servers |
| `checkDNSZone` | `POST /dns/zones/{zoneId}/checks` | `dns_zone_check` | lesen (automatisch) | – | DNS-Zone prüfen |
| `applyDNSDelegation` | `POST /dns/zones/{zoneId}/delegation-apply` | `dns_delegation_apply` | Freigabe | hoch | Delegation per API eintragen |
| `deleteDNSRecord` | `DELETE /dns/zones/{zoneId}/records/{recordId}` | `dns_record_delete` | Freigabe | mittel | DNS-Eintrag löschen |
| `listDNSRecords` | `GET /dns/zones/{zoneId}/records` | `dns_record_list` | lesen (automatisch) | – | Einträge einer DNS-Zone |
| `createDNSRecord` | `POST /dns/zones/{zoneId}/records` | `dns_record_create` | Freigabe | niedrig | DNS-Eintrag anlegen |
| `checkDNSZoneToken` | `POST /dns/zones/{zoneId}/token-check` | `dns_token_check` | lesen (automatisch) | – | Anbieter-Token prüfen |
| `revealDNSTsigKey` | `POST /dns/zones/{zoneId}/tsig-key` | – | ausgeschlossen | – | TSIG-Schlüssel (Secret) zeigt CON10ER nur Menschen im Browser |
| `applyDNSWildcard` | `POST /dns/zones/{zoneId}/wildcard-apply` | `dns_wildcard_apply` | Freigabe | mittel | Wildcard per API eintragen |
| `deleteDNSZone` | `DELETE /dns/zones/{zoneId}` | `dns_zone_delete` | Freigabe (kritisch) | hoch | DNS-Zone löschen |
| `getDNSZone` | `GET /dns/zones/{zoneId}` | `dns_zone_get` | lesen (automatisch) | – | DNS-Zone lesen |
| `updateDNSZone` | `PATCH /dns/zones/{zoneId}` | `dns_zone_update` | Freigabe | mittel | DNS-Zone ändern |
| `listDNSZones` | `GET /dns/zones` | `dns_zone_list` | lesen (automatisch) | – | DNS-Zonen auflisten |
| `createDNSZone` | `POST /dns/zones` | `dns_zone_create` | Freigabe | mittel | DNS-Zone einrichten |
| `checkEdgeWildcard` | `POST /edge/wildcards/{wildcardId}/check` | `wildcard_check` | lesen (automatisch) | – | Wildcard-Weg live prüfen |
| `issueEdgeWildcard` | `POST /edge/wildcards/{wildcardId}/issue` | `wildcard_issue` | Freigabe | mittel | Wildcard-Zertifikat holen |
| `deleteEdgeWildcard` | `DELETE /edge/wildcards/{wildcardId}` | `wildcard_delete` | Freigabe (kritisch) | mittel | Wildcard-Zertifikat entfernen |
| `updateEdgeWildcard` | `PUT /edge/wildcards/{wildcardId}` | `wildcard_update` | Freigabe (kritisch) | hoch | Wildcard-Zertifikat ändern |
| `listEdgeWildcards` | `GET /edge/wildcards` | `wildcard_list` | lesen (automatisch) | – | Wildcard-Zertifikate |
| `createEdgeWildcard` | `POST /edge/wildcards` | `wildcard_create` | Freigabe (kritisch) | hoch | Wildcard-Zertifikat einrichten |

### domains

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `adoptStackDomainRoutes` | `POST /stacks/{stackId}/domains/adopt` | `domains_adopt` | Freigabe | niedrig | Bestehende Routen als Domain übernehmen |
| `setStackDomainDNSRecords` | `POST /stacks/{stackId}/domains/dns-records` | `domains_dns` | Freigabe | niedrig | DNS-Einträge einer Domain beim Anbieter setzen |
| `proposeStackDomains` | `POST /stacks/{stackId}/domains/proposal` | `domains_propose` | lesen (automatisch) | – | Domain-Vorschlag für einen Stack |
| `removeStackDomains` | `DELETE /stacks/{stackId}/domains` | `domains_remove` | Freigabe (kritisch) | hoch | Domain eines Stacks entfernen |
| `getStackDomains` | `GET /stacks/{stackId}/domains` | `domains_get` | lesen (automatisch) | – | Domain eines Stacks |
| `applyStackDomains` | `POST /stacks/{stackId}/domains` | `domains_apply` | Freigabe | mittel | Domain zuweisen |

### environments

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `getHostLoadHistory` | `GET /dashboard/host-load` | `get_dashboard_load` | lesen (automatisch) | – | CPU- und Speicherverlauf |
| `testEnvironmentConnection` | `POST /environment-connection-tests` | `test_environment_connection` | lesen (automatisch) | – | Verbindung testen |
| `createEnrollment` | `POST /environments/{envId}/enrollment` | – | ausgeschlossen | – | Das Einmal-Token des Agenten ist ein Secret: den Befehl holt ein Mensch (Schritt nach environment_create) |
| `checkHostPorts` | `POST /environments/{envId}/ports/check` | `host_ports_check` | lesen (automatisch) | – | Host-Ports prüfen |
| `getHostStats` | `GET /environments/{envId}/stats` | `get_host_stats` | lesen (automatisch) | – | Host-Statistik |
| `deleteEnvironment` | `DELETE /environments/{envId}` | `environment_delete` | Freigabe (kritisch) | kritisch | Umgebung entfernen |
| `getEnvironment` | `GET /environments/{envId}` | `get_environment` | lesen (automatisch) | – | Umgebung |
| `updateEnvironment` | `PATCH /environments/{envId}` | `environment_update` | Freigabe | mittel | Umgebung ändern |
| `listEnvironments` | `GET /environments` | `list_environments` | lesen (automatisch) | – | Umgebungen auflisten |
| `createEnvironment` | `POST /environments` | `environment_create` | Freigabe | mittel | Umgebung hinzufügen |
| `getHostLabelSummary` | `GET /host-labels` | `list_host_labels` | lesen (automatisch) | – | Standorte und Labels |

### externalscan

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `verifyExternalDomain` | `POST /external-scan/domains/{domain}/verification` | – | ausgeschlossen | – | Den DNS-Nachweis einer Domain prüft ein Mensch, der den TXT-Eintrag angelegt hat (Schwachstellen › Extern) |
| `deleteExternalDomain` | `DELETE /external-scan/domains/{domain}` | – | ausgeschlossen | – | Domains und ihre Prüfungen entfernt nur ein Mensch |
| `updateExternalDomain` | `PUT /external-scan/domains/{domain}` | – | ausgeschlossen | – | Die wöchentliche Prüfung einer Domain (kostet Scans) schaltet ein Mensch (Schwachstellen › Extern) |
| `addExternalDomain` | `POST /external-scan/domains` | – | ausgeschlossen | – | Domains für den Externen Scan trägt ein Mensch ein und bestätigt sie per DNS (Schwachstellen › Extern) |
| `getExternalRun` | `GET /external-scan/runs/{runId}` | `get_external_scan` | lesen (automatisch) | – | Externer Scan: Domains und Noten |
| `listExternalRuns` | `GET /external-scan/runs` | `get_external_scan` | lesen (automatisch) | – | Externer Scan: Domains und Noten |
| `startExternalScan` | `POST /external-scan/scans` | `scan_external` | Freigabe | niedrig | Domains von außen prüfen |
| `getExternalScan` | `GET /external-scan` | `get_external_scan` | lesen (automatisch) | – | Externer Scan: Domains und Noten |

### files

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `readContainerFile` | `GET /environments/{envId}/containers/{containerId}/files/content` | – | ausgeschlossen | – | Dateizugriff in Containern bleibt Menschen vorbehalten (Secrets in Dateien) |
| `writeContainerFile` | `PUT /environments/{envId}/containers/{containerId}/files/content` | – | ausgeschlossen | – | Dateizugriff in Containern bleibt Menschen vorbehalten |
| `createContainerDirectory` | `POST /environments/{envId}/containers/{containerId}/files/mkdir` | – | ausgeschlossen | – | Dateizugriff in Containern bleibt Menschen vorbehalten |
| `renameContainerFile` | `POST /environments/{envId}/containers/{containerId}/files/rename` | – | ausgeschlossen | – | Dateizugriff in Containern bleibt Menschen vorbehalten |
| `statContainerFile` | `GET /environments/{envId}/containers/{containerId}/files/stat` | – | ausgeschlossen | – | Dateizugriff in Containern bleibt Menschen vorbehalten |
| `deleteContainerFile` | `DELETE /environments/{envId}/containers/{containerId}/files` | – | ausgeschlossen | – | Dateizugriff in Containern bleibt Menschen vorbehalten |
| `listContainerFiles` | `GET /environments/{envId}/containers/{containerId}/files` | – | ausgeschlossen | – | Dateizugriff in Containern bleibt Menschen vorbehalten (Secrets in Dateien) |
| `readVolumeFile` | `GET /environments/{envId}/volumes/{volumeName}/files/content` | – | ausgeschlossen | – | Dateizugriff in Volumes bleibt Menschen vorbehalten (Secrets in Dateien) |
| `writeVolumeFile` | `PUT /environments/{envId}/volumes/{volumeName}/files/content` | – | ausgeschlossen | – | Dateizugriff in Volumes bleibt Menschen vorbehalten |
| `createVolumeDirectory` | `POST /environments/{envId}/volumes/{volumeName}/files/mkdir` | – | ausgeschlossen | – | Dateizugriff in Volumes bleibt Menschen vorbehalten |
| `renameVolumeFile` | `POST /environments/{envId}/volumes/{volumeName}/files/rename` | – | ausgeschlossen | – | Dateizugriff in Volumes bleibt Menschen vorbehalten |
| `statVolumeFile` | `GET /environments/{envId}/volumes/{volumeName}/files/stat` | – | ausgeschlossen | – | Dateizugriff in Volumes bleibt Menschen vorbehalten |
| `deleteVolumeFile` | `DELETE /environments/{envId}/volumes/{volumeName}/files` | – | ausgeschlossen | – | Dateizugriff in Volumes bleibt Menschen vorbehalten |
| `listVolumeFiles` | `GET /environments/{envId}/volumes/{volumeName}/files` | – | ausgeschlossen | – | Dateizugriff in Volumes bleibt Menschen vorbehalten (Secrets in Dateien) |

### fullbackups

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `estimateFullBackup` | `POST /full-backups/estimate` | `estimate_full_backup` | lesen (automatisch) | – | Größe einer Komplettsicherung schätzen |
| `checkFullBackupFile` | `POST /full-backups/files/{fileId}/check` | `check_full_backup` | lesen (automatisch) | – | Sicherungsdatei prüfen |
| `testRestoreFullBackup` | `POST /full-backups/files/{fileId}/test-restore` | – | ausgeschlossen | – | Probe-Wiederherstellung braucht die Passphrase – nur ein Mensch |
| `deleteFullBackupFile` | `DELETE /full-backups/files/{fileId}` | `full_backup_delete` | Freigabe (kritisch) | hoch | Sicherungsdatei löschen |
| `getFullBackupFile` | `GET /full-backups/files/{fileId}` | `get_full_backup` | lesen (automatisch) | – | Sicherungsdatei |
| `applyFullBackupImport` | `POST /full-backups/imports/{importId}/apply` | – | ausgeschlossen | – | Einspielen entscheidet ein Mensch nach der Vorschau (mit Sicherungspunkt) |
| `planFullBackupImport` | `PUT /full-backups/imports/{importId}/plan` | `full_backup_import_preview` | lesen (automatisch) | – | Import-Vorschau neu rechnen |
| `undoFullBackupImport` | `POST /full-backups/imports/{importId}/undo` | – | ausgeschlossen | – | Rückgängig machen entscheidet ein Mensch |
| `unlockFullBackupImport` | `POST /full-backups/imports/{importId}/unlock` | – | ausgeschlossen | – | Entsperren braucht die Passphrase – nur ein Mensch |
| `cancelFullBackupImport` | `DELETE /full-backups/imports/{importId}` | – | ausgeschlossen | – | Import abbrechen: nur der Mensch, der ihn begonnen hat |
| `getFullBackupImport` | `GET /full-backups/imports/{importId}` | `get_full_backup_import` | lesen (automatisch) | – | Import: Vorschau, Fortschritt, Bericht |
| `listFullBackupImports` | `GET /full-backups/imports` | `list_full_backup_imports` | lesen (automatisch) | – | Importe und Probe-Wiederherstellungen |
| `createFullBackupImport` | `POST /full-backups/imports` | – | ausgeschlossen | – | Import öffnen und hochladen: nur im Browser eines Menschen |
| `changeFullBackupPassphrase` | `POST /full-backups/key/passphrase` | – | ausgeschlossen | – | Passphrase ändert nur ein Mensch |
| `renewFullBackupRecoveryCode` | `POST /full-backups/key/recovery-code` | – | ausgeschlossen | – | Wiederherstellungscode erzeugt und notiert nur ein Mensch |
| `getFullBackupKey` | `GET /full-backups/key` | `get_full_backup_key` | lesen (automatisch) | – | Sicherungsschlüssel (Status) |
| `setupFullBackupKey` | `PUT /full-backups/key` | – | ausgeschlossen | – | Passphrase und Wiederherstellungscode legt nur ein Mensch fest |
| `runFullBackupSchedule` | `POST /full-backups/schedule/run` | `full_backup_run_schedule` | Freigabe | niedrig | Automatische Komplettsicherung jetzt ausführen |
| `getFullBackupSchedule` | `GET /full-backups/schedule` | `get_full_backup_schedule` | lesen (automatisch) | – | Automatische Komplettsicherung |
| `updateFullBackupSchedule` | `PUT /full-backups/schedule` | `full_backup_schedule_update` | Freigabe | mittel | Automatische Komplettsicherung einstellen |
| `getFullBackupSelection` | `GET /full-backups/selection` | `get_full_backup_selection` | lesen (automatisch) | – | Auswahl für eine Teilsicherung |
| `remindFullBackupTenant` | `POST /full-backups/tenants/{tenantId}/remind` | `full_backup_remind_tenant` | Freigabe | niedrig | Mandanten an Komplettsicherung erinnern |
| `listFullBackupTenants` | `GET /full-backups/tenants` | `list_full_backup_tenants` | lesen (automatisch) | – | Komplettsicherung der Mandanten (Status) |
| `getFullBackupOverview` | `GET /full-backups` | `get_full_backup_overview` | lesen (automatisch) | – | Komplettsicherung im Überblick |
| `createFullBackup` | `POST /full-backups` | `full_backup_create` | Freigabe | niedrig | Komplettsicherung erstellen |
| `applySetupRestore` | `POST /setup/restore/{importId}/apply` | – | ausgeschlossen | – | Ersteinrichtung eines leeren Servers: nur im Browser mit Setup-Token |
| `unlockSetupRestore` | `POST /setup/restore/{importId}/unlock` | – | ausgeschlossen | – | Ersteinrichtung eines leeren Servers: nur im Browser mit Setup-Token |
| `getSetupRestore` | `GET /setup/restore/{importId}` | – | ausgeschlossen | – | Ersteinrichtung eines leeren Servers: nur im Browser mit Setup-Token |
| `openSetupRestore` | `POST /setup/restore` | – | ausgeschlossen | – | Ersteinrichtung eines leeren Servers: nur im Browser mit Setup-Token |

### git

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `listStackGitUpdates` | `GET /dashboard/stack-updates` | `list_stack_git_updates` | lesen (automatisch) | – | Neue Commits |
| `deleteGitCredential` | `DELETE /git-credentials/{gitCredentialId}` | `git_credential_delete` | Freigabe | mittel | Git-Zugangsdaten löschen |
| `updateGitCredential` | `PATCH /git-credentials/{gitCredentialId}` | `git_credential_update` | Freigabe | mittel | Git-Zugangsdaten ändern |
| `listGitCredentials` | `GET /git-credentials` | `list_git_credentials` | lesen (automatisch) | – | Git-Zugangsdaten |
| `createGitCredential` | `POST /git-credentials` | `git_credential_create` | Freigabe | niedrig | Git-Zugangsdaten anlegen |
| `applyStackGit` | `POST /stacks/{stackId}/git/apply` | `stack_git_apply` | Freigabe | mittel | Git abgleichen und deployen |
| `syncStackGit` | `POST /stacks/{stackId}/git/sync` | `stack_git_sync` | Freigabe | niedrig | Git abgleichen |
| `deleteStackGitWebhookSecret` | `DELETE /stacks/{stackId}/git/webhook-secret` | `stack_git_webhook_secret_delete` | Freigabe | niedrig | Webhook-Secret entfernen |
| `rotateStackGitWebhookSecret` | `POST /stacks/{stackId}/git/webhook-secret` | – | ausgeschlossen | – | Das neue Webhook-Secret würde nur in der Antwort stehen (Secret für das Modell) |
| `getStackGitWriteback` | `GET /stacks/{stackId}/git/writeback` | `get_stack_git_writeback` | lesen (automatisch) | – | Zurückschreiben prüfen |
| `writeStackGitBack` | `POST /stacks/{stackId}/git/writeback` | `stack_git_writeback` | Freigabe | mittel | Entwurf ins Repository schreiben |
| `deleteStackGit` | `DELETE /stacks/{stackId}/git` | `stack_git_disconnect` | Freigabe | niedrig | Git trennen |
| `getStackGit` | `GET /stacks/{stackId}/git` | `get_stack_git` | lesen (automatisch) | – | Git-Quelle eines Stacks |
| `putStackGit` | `PUT /stacks/{stackId}/git` | `stack_git_configure` | Freigabe | mittel | Stack mit Git verbinden |

### handbook

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `getHandbookArticle` | `GET /handbook/articles/{chapter}/{article}` | `handbook.read` | lesen (automatisch) | – | Handbuch lesen |
| `sendHandbookFeedback` | `POST /handbook/feedback` | – | ausgeschlossen | – | Rückmeldung zum Handbuch gibt ein Mensch |
| `searchHandbook` | `GET /handbook/search` | `handbook.search` | lesen (automatisch) | – | Handbuch durchsuchen |
| `getHandbook` | `GET /handbook` | `get_handbook_index` | lesen (automatisch) | – | Inhaltsverzeichnis des Handbuchs |

### identity

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `listGroupMappings` | `GET /identity-providers/{providerId}/group-mappings` | `list_group_mappings` | lesen (automatisch) | – | Gruppen-Zuordnungen |
| `replaceGroupMappings` | `PUT /identity-providers/{providerId}/group-mappings` | – | ausgeschlossen | – | Gruppen-Zuordnungen vergeben Rollen bei der Anmeldung: nur Menschen |
| `testIdentityProvider` | `POST /identity-providers/{providerId}/test` | – | ausgeschlossen | – | Test mit Passwort eines Benutzers: nur Menschen |
| `deleteIdentityProvider` | `DELETE /identity-providers/{providerId}` | – | ausgeschlossen | – | Identitätsanbieter steuern die Anmeldung: nur Menschen |
| `getIdentityProvider` | `GET /identity-providers/{providerId}` | `get_identity_provider` | lesen (automatisch) | – | Identitätsanbieter |
| `updateIdentityProvider` | `PUT /identity-providers/{providerId}` | – | ausgeschlossen | – | Identitätsanbieter steuern die Anmeldung und enthalten Secrets: nur Menschen |
| `listIdentityProviders` | `GET /identity-providers` | `list_identity_providers` | lesen (automatisch) | – | Identitätsanbieter |
| `createIdentityProvider` | `POST /identity-providers` | – | ausgeschlossen | – | Identitätsanbieter steuern die Anmeldung und enthalten Secrets: nur Menschen |
| `getAuthSettings` | `GET /settings/auth` | `get_auth_settings` | lesen (automatisch) | – | Anmelde-Richtlinie |
| `updateAuthSettings` | `PUT /settings/auth` | – | ausgeschlossen | – | Anmelde-Richtlinie (MFA): nur Menschen |

### jobs

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `listJobTypes` | `GET /job-types` | `list_job_types` | lesen (automatisch) | – | Job-Typen |
| `cancelJob` | `POST /jobs/{jobId}/cancel` | `job_cancel` | Freigabe | niedrig | Job abbrechen |
| `getJob` | `GET /jobs/{jobId}` | `get_job` | lesen (automatisch) | – | Job mit Protokoll |
| `listJobs` | `GET /jobs` | `list_jobs` | lesen (automatisch) | – | Jobs auflisten |
| `createJob` | `POST /jobs` | `job_create` | Freigabe | mittel | Job starten |

### kubernetes

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `listKubernetesConfigs` | `GET /environments/{envId}/kubernetes/configs` | – | ausgeschlossen | – | ConfigMaps und Secrets verwaltet ein Mensch; Manifeste wendet k8s_apply_manifest an |
| `applyKubernetesManifest` | `POST /environments/{envId}/kubernetes/manifest-applies` | `k8s_apply_manifest` | Freigabe | mittel | Kubernetes-Manifest anwenden |
| `previewKubernetesManifest` | `POST /environments/{envId}/kubernetes/manifest-previews` | `k8s_apply_manifest` | Freigabe | mittel | Kubernetes-Manifest anwenden |
| `listKubernetesNodes` | `GET /environments/{envId}/kubernetes/nodes` | `k8s_list_nodes` | lesen (automatisch) | – | Kubernetes-Nodes |
| `getKubernetesOverview` | `GET /environments/{envId}/kubernetes/overview` | – | ausgeschlossen | – | Zähler für Seitenleiste und Kopf der Seiten; k8s_list_workloads, k8s_list_pods und k8s_list_nodes liefern die Daten |
| `getKubernetesPod` | `GET /environments/{envId}/kubernetes/pods/{namespace}/{name}` | – | ausgeschlossen | – | Einzelner Pod: k8s_list_pods und k8s_get_workload liefern dieselben Angaben |
| `listKubernetesPods` | `GET /environments/{envId}/kubernetes/pods` | `k8s_list_pods` | lesen (automatisch) | – | Kubernetes-Pods auflisten |
| `listKubernetesServices` | `GET /environments/{envId}/kubernetes/services` | `k8s_list_services` | lesen (automatisch) | – | Kubernetes-Services und Ingresses |
| `getKubernetesWorkloadPods` | `GET /environments/{envId}/kubernetes/workloads/{namespace}/{kind}/{name}/pods` | `k8s_get_workload` | lesen (automatisch) | – | Kubernetes-Workload mit Pods |
| `restartKubernetesWorkload` | `POST /environments/{envId}/kubernetes/workloads/{namespace}/{kind}/{name}/restart` | `k8s_restart_workload` | Freigabe | mittel | Workload neu starten |
| `scaleKubernetesWorkload` | `POST /environments/{envId}/kubernetes/workloads/{namespace}/{kind}/{name}/scale` | `k8s_scale_workload` | Freigabe | mittel | Workload skalieren |
| `listKubernetesWorkloads` | `GET /environments/{envId}/kubernetes/workloads` | `k8s_list_workloads` | lesen (automatisch) | – | Kubernetes-Workloads auflisten |
| `getKubernetesObjectYaml` | `GET /environments/{envId}/kubernetes/yaml` | – | ausgeschlossen | – | Rohdaten eines Objekts für den YAML-Dialog; die k8s_*-Werkzeuge liefern die Angaben aufbereitet |
| `testKubernetesConnection` | `POST /kubernetes-connection-tests` | – | ausgeschlossen | – | Test mit eingegebenen Zugangsdaten (Token, Kubeconfig) gehört ins Formular |
| `createKubernetesEnvironment` | `POST /kubernetes-environments` | – | ausgeschlossen | – | Zugangsdaten (Token, Kubeconfig) sind Secrets: einen Cluster fügt ein Mensch hinzu |
| `listKubeconfigContexts` | `POST /kubernetes-kubeconfig-contexts` | – | ausgeschlossen | – | Gehört zur Seite Host hinzufügen (die Kubeconfig enthält Secrets) |
| `listKubernetesNamespaces` | `POST /kubernetes-namespace-lists` | – | ausgeschlossen | – | Gehört zur Seite Host hinzufügen (mit eingegebenen Zugangsdaten) |

### license

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `checkLicense` | `POST /license/check` | `license_check` | lesen (automatisch) | – | Lizenz jetzt online prüfen |
| `importLicenseEolFile` | `POST /license/eol-file` | – | ausgeschlossen | – | EOL-Datei von ACTIV.8: lädt ein Mensch im Browser hoch (Einstellungen › Server › Lizenz) |
| `importLicenseFile` | `POST /license/file` | – | ausgeschlossen | – | Offline-Lizenzdatei: lädt ein Mensch im Browser hoch (Einstellungen › Server › Lizenz) |
| `removeLicenseKey` | `DELETE /license/key` | `license_remove` | Freigabe (kritisch) | hoch | Lizenz entfernen |
| `setLicenseKey` | `PUT /license/key` | `license_set` | Freigabe | mittel | Lizenzschlüssel eintragen |
| `importLicenseKeysFile` | `POST /license/keys-file` | – | ausgeschlossen | – | Öffentliche Schlüssel von ACTIV.8: lädt ein Mensch im Browser hoch (Einstellungen › Server › Lizenz) |
| `getLicenseSummary` | `GET /license/summary` | – | ausgeschlossen | – | Kurzfassung der Lizenz für Kennzeichnungen der Oberfläche; license_status enthält alles |
| `getLicense` | `GET /license` | `license_status` | lesen (automatisch) | – | Lizenz und Edition |

### monitoring

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `testAlertRule` | `POST /monitoring/alert-rules/{ruleId}/test` | `alert_rule_test` | Freigabe | niedrig | Testalarm senden |
| `deleteAlertRule` | `DELETE /monitoring/alert-rules/{ruleId}` | `alert_rule_delete` | Freigabe | mittel | Alarmregel löschen |
| `updateAlertRule` | `PATCH /monitoring/alert-rules/{ruleId}` | `alert_rule_update` | Freigabe | niedrig | Alarmregel ändern |
| `listAlertRules` | `GET /monitoring/alert-rules` | `alert_rule_list` | lesen (automatisch) | – | Alarmregeln |
| `createAlertRule` | `POST /monitoring/alert-rules` | `alert_rule_create` | Freigabe | niedrig | Alarmregel anlegen |
| `acknowledgeMonitoringIncident` | `POST /monitoring/incidents/{incidentId}/acknowledge` | `incident_acknowledge` | Freigabe | niedrig | Vorfall bestätigen |
| `listMonitoringIncidents` | `GET /monitoring/incidents` | `incident_list` | lesen (automatisch) | – | Vorfälle |
| `getMonitoringOverview` | `GET /monitoring/overview` | `monitoring_overview` | lesen (automatisch) | – | Monitoring-Überblick |
| `getPrometheusSettings` | `GET /monitoring/prometheus` | – | ausgeschlossen | – | Prometheus-Export richtet ein Mensch ein (Einstellung der Plattform) |
| `updatePrometheusSettings` | `PUT /monitoring/prometheus` | – | ausgeschlossen | – | Der Token des Prometheus-Exports ist ein Geheimnis: ein Mensch erzeugt ihn |
| `queryMonitoring` | `GET /monitoring/query` | `monitoring_query` | lesen (automatisch) | – | Monitoring-Verlauf |
| `deleteStatusPage` | `DELETE /monitoring/status-pages/{pageId}` | `status_page_delete` | Freigabe | mittel | Statusseite löschen |
| `updateStatusPage` | `PATCH /monitoring/status-pages/{pageId}` | `status_page_update` | Freigabe | mittel | Statusseite ändern |
| `listStatusPages` | `GET /monitoring/status-pages` | `status_page_list` | lesen (automatisch) | – | Statusseiten |
| `createStatusPage` | `POST /monitoring/status-pages` | `status_page_create` | Freigabe | mittel | Statusseite anlegen |
| `runUptimeCheck` | `POST /monitoring/uptime-checks/{checkId}/run` | `uptime_run` | lesen (automatisch) | – | Uptime-Check jetzt prüfen |
| `deleteUptimeCheck` | `DELETE /monitoring/uptime-checks/{checkId}` | `uptime_delete` | Freigabe | mittel | Uptime-Check löschen |
| `getUptimeCheck` | `GET /monitoring/uptime-checks/{checkId}` | `uptime_get` | lesen (automatisch) | – | Uptime-Check |
| `updateUptimeCheck` | `PATCH /monitoring/uptime-checks/{checkId}` | `uptime_update` | Freigabe | niedrig | Uptime-Check ändern |
| `listUptimeChecks` | `GET /monitoring/uptime-checks` | `uptime_list` | lesen (automatisch) | – | Uptime-Checks |
| `createUptimeCheck` | `POST /monitoring/uptime-checks` | `uptime_create` | Freigabe | niedrig | Uptime-Check anlegen |
| `listUptimeSuggestions` | `GET /monitoring/uptime-suggestions` | `uptime_suggestions` | lesen (automatisch) | – | Uptime-Vorschläge |
| `getPublicStatusPage` | `GET /public/status/{slug}` | – | ausgeschlossen | – | Öffentliche Ansicht ohne Anmeldung; status_page_list und uptime_list liefern dieselben Daten |

### notifications

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `testNotificationChannel` | `POST /notification-channels/{channelId}/test` | `notification_channel_test` | Freigabe | niedrig | Testnachricht |
| `deleteNotificationChannel` | `DELETE /notification-channels/{channelId}` | `notification_channel_delete` | Freigabe | mittel | Kanal löschen |
| `getNotificationChannel` | `GET /notification-channels/{channelId}` | `get_notification_channel` | lesen (automatisch) | – | Kanal |
| `updateNotificationChannel` | `PUT /notification-channels/{channelId}` | `notification_channel_update` | Freigabe | niedrig | Kanal ändern |
| `listNotificationChannels` | `GET /notification-channels` | `list_notification_channels` | lesen (automatisch) | – | Kanäle |
| `createNotificationChannel` | `POST /notification-channels` | `notification_channel_create` | Freigabe | niedrig | Kanal anlegen |
| `listNotificationEvents` | `GET /notification-events` | `list_notification_events` | lesen (automatisch) | – | Ereignisse |
| `deleteNotificationRule` | `DELETE /notification-rules/{ruleId}` | `notification_rule_delete` | Freigabe | niedrig | Regel löschen |
| `updateNotificationRule` | `PUT /notification-rules/{ruleId}` | `notification_rule_update` | Freigabe | niedrig | Regel ändern |
| `listNotificationRules` | `GET /notification-rules` | `list_notification_rules` | lesen (automatisch) | – | Regeln |
| `createNotificationRule` | `POST /notification-rules` | `notification_rule_create` | Freigabe | niedrig | Regel anlegen |

### proxy

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `getEdgeAccessLog` | `GET /edge/access-log` | `edge_access_log` | lesen (automatisch) | – | Zugriffslog von CON10ER Edge |
| `deleteRouteUser` | `DELETE /edge/route-users/{userId}` | `route_user_delete` | Freigabe | mittel | Routen-Benutzer löschen |
| `updateRouteUser` | `PATCH /edge/route-users/{userId}` | `route_user_change` | Freigabe | mittel | Routen-Benutzer ändern |
| `listRouteUsers` | `GET /edge/route-users` | `route_user_list` | lesen (automatisch) | – | Routen-Benutzer |
| `createRouteUser` | `POST /edge/route-users` | `route_user_create` | Freigabe | mittel | Routen-Benutzer anlegen |
| `getEdgeStatus` | `GET /edge/status` | `edge_status` | lesen (automatisch) | – | Zustand von CON10ER Edge |
| `checkGateway` | `POST /environments/{envId}/gateway/check` | `gateway_check` | lesen (automatisch) | – | Verbindungstest eines Gateways |
| `suggestGatewayMode` | `GET /environments/{envId}/gateway/suggestion` | `gateway_suggest` | lesen (automatisch) | – | Modus-Vorschlag für ein Gateway |
| `removeGateway` | `DELETE /environments/{envId}/gateway` | `gateway_remove` | Freigabe (kritisch) | hoch | Gateway entfernen |
| `getGateway` | `GET /environments/{envId}/gateway` | `gateway_get` | lesen (automatisch) | – | Gateway eines Hosts |
| `setupGateway` | `PUT /environments/{envId}/gateway` | `gateway_setup` | Freigabe | mittel | Gateway einrichten |
| `getGateControlAccessLog` | `GET /gatecontrol/access-log` | `proxy_access_log` | lesen (automatisch) | – | Zugriffslog des Eingangs |
| `listGateControlConflicts` | `GET /gatecontrol/conflicts` | `gatecontrol_conflicts` | lesen (automatisch) | – | Konflikte in GateControl |
| `connectGateControl` | `POST /gatecontrol/connect` | `gatecontrol_connect` | Freigabe | mittel | Mit GateControl verbinden |
| `listGateways` | `GET /gatecontrol/gateways` | `gateway_status` | lesen (automatisch) | – | Gateways der Hosts |
| `syncGateControl` | `POST /gatecontrol/sync` | `gatecontrol_sync` | Freigabe | niedrig | Jetzt abgleichen |
| `testGateControl` | `POST /gatecontrol/test` | `gatecontrol_test` | lesen (automatisch) | – | GateControl-Verbindung testen |
| `disconnectGateControl` | `DELETE /gatecontrol` | `gatecontrol_disconnect` | Freigabe (kritisch) | hoch | Von GateControl trennen |
| `getGateControl` | `GET /gatecontrol` | `gatecontrol_status` | lesen (automatisch) | – | GateControl-Verbindung |
| `getIngress` | `GET /ingress` | `host_platforms`, `ingress_get` | lesen (automatisch) | – | Plattformen und Eingang der Hosts; Eingang |
| `updateIngress` | `PUT /ingress` | `ingress_set` | Freigabe (kritisch) | hoch | Eingang wählen |
| `retryProxyCertificate` | `POST /proxy/certificates/{name}/retry` | `certificate_renew` | Freigabe | mittel | Zertifikat neu anfordern |
| `listProxyCertificates` | `GET /proxy/certificates` | `certificate_list` | lesen (automatisch) | – | Zertifikate |
| `deleteProxyRoute` | `DELETE /proxy/routes/{routeId}` | `route_delete` | Freigabe | hoch | Route löschen |
| `getProxyRoute` | `GET /proxy/routes/{routeId}` | `route_get` | lesen (automatisch) | – | Route |
| `updateProxyRoute` | `PUT /proxy/routes/{routeId}` | `route_update` | Freigabe | mittel | Route ändern |
| `listProxyRoutes` | `GET /proxy/routes` | `route_list` | lesen (automatisch) | – | Routen (Domains) |
| `createProxyRoute` | `POST /proxy/routes` | `route_create` | Freigabe | mittel | Route anlegen |
| `getProxySettings` | `GET /proxy/settings` | `proxy_get_settings` | lesen (automatisch) | – | Standards für Routen |
| `updateProxySettings` | `PUT /proxy/settings` | `proxy_update_settings` | Freigabe | mittel | Standards für Routen ändern |

### resources

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `checkImageUpdates` | `POST /environments/{envId}/image-updates/check` | `image_updates_check` | Freigabe | niedrig | Nach Image-Updates suchen |
| `listImageUpdates` | `GET /environments/{envId}/image-updates` | `list_image_updates` | lesen (automatisch) | – | Image-Updates |
| `pullImage` | `POST /environments/{envId}/images/pull` | `image_pull` | Freigabe | niedrig | Image laden |
| `removeImage` | `DELETE /environments/{envId}/images/{imageId}` | `image_remove` | Freigabe | mittel | Image entfernen |
| `listImages` | `GET /environments/{envId}/images` | `list_images` | lesen (automatisch) | – | Images auflisten |
| `removeNetwork` | `DELETE /environments/{envId}/networks/{networkId}` | `network_remove` | Freigabe | mittel | Netzwerk entfernen |
| `listNetworks` | `GET /environments/{envId}/networks` | `list_networks` | lesen (automatisch) | – | Netzwerke |
| `pruneResources` | `POST /environments/{envId}/prune` | `prune_resources` | Freigabe (kritisch) | hoch | Unbenutztes entfernen |
| `removeVolume` | `DELETE /environments/{envId}/volumes/{volumeName}` | `volume_remove` | Freigabe (kritisch) | hoch | Volume entfernen |
| `listVolumes` | `GET /environments/{envId}/volumes` | `list_volumes` | lesen (automatisch) | – | Volumes |

### scanmodules

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `removeScanModuleAddonKey` | `DELETE /scan-modules/admin/addon-keys/{keyId}` | – | ausgeschlossen | – | Lizenzschlüssel der Scanner-Add-ons entfernt nur ein Mensch (Einstellungen › Server › Scanner-Module) |
| `addScanModuleAddonKey` | `POST /scan-modules/admin/addon-keys` | – | ausgeschlossen | – | Lizenzschlüssel der Scanner-Add-ons trägt nur ein Mensch ein (Einstellungen › Server › Scanner-Module) |
| `exportScanModuleBilling` | `GET /scan-modules/admin/billing/export` | – | ausgeschlossen | – | Abrechnungsdatei für den Betreiber: Download im Browser |
| `getScanModuleBilling` | `GET /scan-modules/admin/billing` | – | ausgeschlossen | – | Abrechnung der Scanner-Module: nur für den Betreiber in der Oberfläche |
| `setScanModuleOffer` | `PUT /scan-modules/admin/offers/{tenantId}/{module}` | – | ausgeschlossen | – | Preise und Angebote der Scanner-Module verwaltet der Betreiber in der Oberfläche (Einstellungen › Server › Scanner-Module) |
| `setScanModuleSettings` | `PUT /scan-modules/admin/settings` | – | ausgeschlossen | – | Preise und Angebote der Scanner-Module verwaltet der Betreiber in der Oberfläche (Einstellungen › Server › Scanner-Module) |
| `getScanModuleAdmin` | `GET /scan-modules/admin` | – | ausgeschlossen | – | Preise und Angebote der Scanner-Module verwaltet der Betreiber in der Oberfläche (Einstellungen › Server › Scanner-Module) |
| `listConfigRules` | `GET /scan-modules/config/rules` | `get_scan_modules` | lesen (automatisch) | – | Scanner-Module des Mandanten |
| `listKubernetesRules` | `GET /scan-modules/kubernetes/rules` | `k8s_fix_suggestion` | lesen (automatisch) | – | Korrektur eines Kubernetes-Befunds |
| `getKubernetesCheckSettings` | `GET /scan-modules/kubernetes/settings` | – | ausgeschlossen | – | Ob nach jedem Manifest die Kubernetes-Prüfung läuft, stellt ein Mensch ein (Schwachstellen › Kubernetes) |
| `setKubernetesCheckSettings` | `PUT /scan-modules/kubernetes/settings` | – | ausgeschlossen | – | Ob nach jedem Manifest die Kubernetes-Prüfung läuft, stellt ein Mensch ein (Schwachstellen › Kubernetes) |
| `getScanModuleOverview` | `GET /scan-modules/overview` | `get_scan_overview` | lesen (automatisch) | – | Schwachstellen-Übersicht |
| `exportModuleRun` | `GET /scan-modules/runs/{runId}/export` | – | ausgeschlossen | – | Datei für den Browser; get_module_run liefert dieselben Befunde |
| `deleteModuleRun` | `DELETE /scan-modules/runs/{runId}` | – | ausgeschlossen | – | Prüfergebnisse löscht nur ein Mensch |
| `getModuleRun` | `GET /scan-modules/runs/{runId}` | `get_module_run` | lesen (automatisch) | – | Prüfung eines Scanner-Moduls |
| `listModuleRuns` | `GET /scan-modules/runs` | `get_module_run` | lesen (automatisch) | – | Prüfung eines Scanner-Moduls |
| `listSbomPackages` | `GET /scan-modules/sbom/packages` | `list_sbom_packages` | lesen (automatisch) | – | SBOM und Lizenzen |
| `moveSecretToVault` | `POST /scan-modules/secrets/findings/vault` | `secret_to_vault` | Freigabe | mittel | Secret in den Tresor verschieben |
| `setScanModuleCap` | `PUT /scan-modules/{module}/booking/cap` | – | ausgeschlossen | – | Die Kostengrenze eines Moduls setzt nur ein Mandanten-Admin in der Oberfläche (Einstellungen › Mandant › Scanner) |
| `cancelScanModule` | `DELETE /scan-modules/{module}/booking` | – | ausgeschlossen | – | Scanner-Module kündigt nur ein Mandanten-Admin in der Oberfläche (Einstellungen › Mandant › Scanner) |
| `bookScanModule` | `POST /scan-modules/{module}/booking` | – | ausgeschlossen | – | Scanner-Module bucht nur ein Mandanten-Admin in der Oberfläche (Einstellungen › Mandant › Scanner), mit Bestätigung des Preises |
| `listModuleFindings` | `GET /scan-modules/{module}/findings` | `list_module_findings` | lesen (automatisch) | – | Befunde eines Scanner-Moduls |
| `quoteScanModule` | `GET /scan-modules/{module}/quote` | `get_scan_modules` | lesen (automatisch) | – | Scanner-Module des Mandanten |
| `startModuleScan` | `POST /scan-modules/{module}/scans` | `scan_config`, `scan_host`, `scan_k8s`, `scan_sbom`, `scan_secrets` | Freigabe | niedrig | Konfiguration prüfen; Host-Check (CIS); Kubernetes-Cluster prüfen; SBOM erstellen; Secrets suchen |
| `getScanModules` | `GET /scan-modules` | `get_scan_modules` | lesen (automatisch) | – | Scanner-Module des Mandanten |

### scans

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `listLatestScans` | `GET /environments/{envId}/scans/latest` | `list_scans` | lesen (automatisch) | – | Letzte Scans |
| `startScan` | `POST /environments/{envId}/scans` | `scan_image` | Freigabe | niedrig | Image scannen |
| `deleteScanException` | `DELETE /scan-exceptions/{exceptionId}` | `scan_exception_delete` | Freigabe | niedrig | Ausnahme löschen |
| `updateScanException` | `PUT /scan-exceptions/{exceptionId}` | `scan_exception_update` | Freigabe | mittel | Ausnahme ändern |
| `listScanExceptions` | `GET /scan-exceptions` | `list_scan_exceptions` | lesen (automatisch) | – | Ausnahmen |
| `createScanException` | `POST /scan-exceptions` | `scan_exception_create` | Freigabe | mittel | Ausnahme anlegen |
| `getModuleRunAssessment` | `GET /scan-modules/runs/{runId}/assessment` | `get_module_run` | lesen (automatisch) | – | Prüfung eines Scanner-Moduls |
| `startModuleRunAssessment` | `POST /scan-modules/runs/{runId}/assessment` | – | ausgeschlossen | – | Die KI-Einordnung startet beim Öffnen des Ergebnisses; der Assistent ordnet selbst ein (get_module_run) |
| `deleteScanPolicy` | `DELETE /scan-policies/{policyId}` | `scan_policy_delete` | Freigabe | mittel | Scan-Richtlinie löschen |
| `updateScanPolicy` | `PUT /scan-policies/{policyId}` | `scan_policy_update` | Freigabe | mittel | Scan-Richtlinie ändern |
| `listScanPolicies` | `GET /scan-policies` | `list_scan_policies` | lesen (automatisch) | – | Scan-Richtlinien |
| `createScanPolicy` | `POST /scan-policies` | `scan_policy_create` | Freigabe | mittel | Scan-Richtlinie anlegen |
| `getScanAssessment` | `GET /scans/{scanId}/assessment` | `get_scan` | lesen (automatisch) | – | Scan-Befunde |
| `startScanAssessment` | `POST /scans/{scanId}/assessment` | – | ausgeschlossen | – | Die KI-Einordnung startet beim Öffnen des Ergebnisses; der Assistent ordnet selbst ein (get_scan) |
| `exportScan` | `GET /scans/{scanId}/export` | `export_scan_report` | lesen (automatisch) | – | Scan-Bericht für Entwickler |
| `deleteScan` | `DELETE /scans/{scanId}` | `scan_delete` | Freigabe | niedrig | Scan löschen |
| `getScan` | `GET /scans/{scanId}` | `get_scan` | lesen (automatisch) | – | Scan-Befunde |
| `listScans` | `GET /scans` | `list_scan_runs` | lesen (automatisch) | – | Scan-Läufe |
| `getAssessmentSettings` | `GET /settings/scanning/assessment` | – | ausgeschlossen | – | Ob die KI Scan-Ergebnisse einordnet, stellt ein Mensch in der Oberfläche ein (Einstellungen › Mandant › Schwachstellen-Scans) |
| `setAssessmentSettings` | `PUT /settings/scanning/assessment` | – | ausgeschlossen | – | Ob die KI Scan-Ergebnisse einordnet, stellt ein Mensch in der Oberfläche ein (Einstellungen › Mandant › Schwachstellen-Scans) |
| `getTenantScanSettings` | `GET /settings/scanning/tenant` | `get_scanner_setting` | lesen (automatisch) | – | Scanner des Mandanten |
| `setTenantScanSettings` | `PUT /settings/scanning/tenant` | – | ausgeschlossen | – | Den Scanner des Mandanten wählt ein Mensch in der Oberfläche (Einstellungen › Mandant › Schwachstellen-Scans) |
| `getScanSettings` | `GET /settings/scanning` | – | ausgeschlossen | – | Den Standard-Scanner stellt der Betreiber in der Oberfläche ein (Einstellungen › Server › Schwachstellen-Scans) |
| `setScanSettings` | `PUT /settings/scanning` | – | ausgeschlossen | – | Den Standard-Scanner stellt der Betreiber in der Oberfläche ein (Einstellungen › Server › Schwachstellen-Scans) |

### schedules

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `previewCron` | `GET /cron-preview` | `preview_cron` | lesen (automatisch) | – | Cron-Ausdruck prüfen |
| `runSchedule` | `POST /schedules/{scheduleId}/run` | `schedule_run` | Freigabe | mittel | Zeitplan jetzt ausführen |
| `deleteSchedule` | `DELETE /schedules/{scheduleId}` | `schedule_delete` | Freigabe | mittel | Zeitplan löschen |
| `getSchedule` | `GET /schedules/{scheduleId}` | `get_schedule` | lesen (automatisch) | – | Zeitplan |
| `updateSchedule` | `PUT /schedules/{scheduleId}` | `schedule_update` | Freigabe | niedrig | Zeitplan ändern |
| `listSchedules` | `GET /schedules` | `list_schedules` | lesen (automatisch) | – | Zeitpläne |
| `createSchedule` | `POST /schedules` | `schedule_create` | Freigabe | niedrig | Zeitplan anlegen |

### settings

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `testRegistryCredential` | `POST /registry-credentials/test` | `test_registry_credential` | lesen (automatisch) | – | Registry-Anmeldung testen |
| `deleteRegistryCredential` | `DELETE /registry-credentials/{credentialId}` | `registry_credential_delete` | Freigabe | mittel | Registry-Zugang löschen |
| `updateRegistryCredential` | `PUT /registry-credentials/{credentialId}` | `registry_credential_update` | Freigabe | niedrig | Registry-Zugang ändern |
| `listRegistryCredentials` | `GET /registry-credentials` | `list_registry_credentials` | lesen (automatisch) | – | Registry-Zugänge |
| `createRegistryCredential` | `POST /registry-credentials` | `registry_credential_create` | Freigabe | niedrig | Registry-Zugang anlegen |
| `testSystemEmail` | `POST /settings/system-email/test` | – | ausgeschlossen | – | Testmail an die eigene Adresse: nur ein Mensch |
| `deleteSystemEmail` | `DELETE /settings/system-email` | – | ausgeschlossen | – | E-Mail-Versand schaltet ein Admin in der Oberfläche aus (Einstellungen › Server › E-Mail-Versand) |
| `getSystemEmail` | `GET /settings/system-email` | – | ausgeschlossen | – | E-Mail-Versand richtet ein Admin in der Oberfläche ein (Einstellungen › Server › E-Mail-Versand) |
| `setSystemEmail` | `PUT /settings/system-email` | – | ausgeschlossen | – | E-Mail-Versand richtet ein Admin in der Oberfläche ein (Einstellungen › Server › E-Mail-Versand) |
| `checkServerTLSPort` | `POST /system/tls/check-port` | `check_server_tls_port` | lesen (automatisch) | – | Port 80 prüfen |
| `renewServerTLS` | `POST /system/tls/renew` | `server_tls_renew` | Freigabe | niedrig | Zertifikat erneuern |
| `getServerTLS` | `GET /system/tls` | `get_server_tls` | lesen (automatisch) | – | HTTPS im Server |
| `updateServerTLS` | `PUT /system/tls` | `server_tls_update` | Freigabe (kritisch) | hoch | HTTPS-Einstellungen ändern |
| `updateAgents` | `POST /system/updates/agents` | `agents_update` | Freigabe (kritisch) | hoch | Agenten aktualisieren |
| `applyServerUpdate` | `POST /system/updates/apply` | `server_update_apply` | Freigabe (kritisch) | hoch | Server aktualisieren |
| `checkUpdates` | `POST /system/updates/check` | `check_updates` | lesen (automatisch) | – | Nach Updates suchen |
| `updateUpdateSettings` | `PUT /system/updates/settings` | `update_settings` | Freigabe | niedrig | Update-Einstellungen |
| `getUpdates` | `GET /system/updates` | `get_updates` | lesen (automatisch) | – | Updates |

### stacks

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `clearStackGroup` | `DELETE /environments/{envId}/compose-projects/{project}/group` | `stack_group_clear` | Freigabe | niedrig | Stack aus seiner Gruppe nehmen |
| `setStackGroup` | `PUT /environments/{envId}/compose-projects/{project}/group` | `stack_group_set` | Freigabe | niedrig | Stack einer Gruppe zuordnen |
| `listStacks` | `GET /environments/{envId}/stacks` | `list_stacks` | lesen (automatisch) | – | Stacks auflisten |
| `createStack` | `POST /environments/{envId}/stacks` | `stack_create` | Freigabe | niedrig | Stack anlegen |
| `deleteStackGroup` | `DELETE /stack-groups/{groupId}` | `stack_group_delete` | Freigabe | niedrig | Stack-Gruppe auflösen |
| `renameStackGroup` | `PATCH /stack-groups/{groupId}` | `stack_group_rename` | Freigabe | niedrig | Stack-Gruppe umbenennen |
| `listStackGroups` | `GET /stack-groups` | `list_stack_groups` | lesen (automatisch) | – | Stack-Gruppen |
| `stackAction` | `POST /stacks/{stackId}/actions/{action}` | `stack_action` | Freigabe | mittel | Compose-Befehl |
| `deployStack` | `POST /stacks/{stackId}/deploy` | `stack_deploy` | Freigabe | mittel | Stack deployen |
| `saveStackDraft` | `PUT /stacks/{stackId}/draft` | `stack_update_draft` | Freigabe | mittel | Compose-Entwurf ändern |
| `getStackLayout` | `GET /stacks/{stackId}/layout` | – | ausgeschlossen | – | Nur Darstellung (Positionen der grafischen Ansicht) |
| `putStackLayout` | `PUT /stacks/{stackId}/layout` | – | ausgeschlossen | – | Nur Darstellung (Positionen der grafischen Ansicht) |
| `getStackOperation` | `GET /stacks/{stackId}/operations/{operationId}` | `get_stack_operation` | lesen (automatisch) | – | Stack-Vorgang mit Ausgabe |
| `listStackOperations` | `GET /stacks/{stackId}/operations` | `list_stack_operations` | lesen (automatisch) | – | Stack-Vorgänge |
| `planStack` | `POST /stacks/{stackId}/plan` | `stack_plan` | lesen (automatisch) | – | Probelauf eines Deploys |
| `getStackRevision` | `GET /stacks/{stackId}/revisions/{revision}` | `get_stack_revision` | lesen (automatisch) | – | Revision mit Inhalt |
| `listStackRevisions` | `GET /stacks/{stackId}/revisions` | `list_stack_revisions` | lesen (automatisch) | – | Revisionen |
| `checkStackScanPolicy` | `POST /stacks/{stackId}/scan-check` | `check_stack_scan_policy` | lesen (automatisch) | – | Scan-Richtlinie prüfen |
| `moveStackSecretToVault` | `POST /stacks/{stackId}/secrets/{name}/move-to-vault` | – | ausgeschlossen | – | Verschiebt einen Secret-Wert; entscheidet nur ein Mensch |
| `revealStackSecret` | `POST /stacks/{stackId}/secrets/{name}/reveal` | – | ausgeschlossen | – | Secret-Werte erreichen nie ein Modell |
| `deleteStackSecret` | `DELETE /stacks/{stackId}/secrets/{name}` | `stack_secret_delete` | Freigabe | mittel | Secret löschen |
| `setStackSecret` | `PUT /stacks/{stackId}/secrets/{name}` | `stack_secret_set` | Freigabe | mittel | Secret setzen |
| `listStackSecrets` | `GET /stacks/{stackId}/secrets` | `list_stack_secrets` | lesen (automatisch) | – | Namen der Secrets |
| `validateStack` | `POST /stacks/{stackId}/validate` | `stack_validate` | lesen (automatisch) | – | Compose prüfen |
| `getStackVariables` | `GET /stacks/{stackId}/variables` | `stack_variables` | lesen (automatisch) | – | Erwartete Variablen |
| `deleteStack` | `DELETE /stacks/{stackId}` | `stack_delete` | Freigabe (kritisch) | hoch | Stack löschen |
| `getStack` | `GET /stacks/{stackId}` | `get_stack` | lesen (automatisch) | – | Stack mit Compose-Datei |

### support

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `endRemoteSupportGrant` | `DELETE /remote-support/grants/{grantId}` | – | ausgeschlossen | – | Fernsupport trennt der Mensch, der ihn freigegeben hat, oder der Betreiber |
| `createRemoteSupportGrant` | `POST /remote-support/grants` | – | ausgeschlossen | – | Fernsupport gibt nur ein Mensch frei (Hilfe & Support › Fernsupport), nie ein Assistent |
| `getRemoteSupport` | `GET /remote-support` | – | ausgeschlossen | – | Fernsupport gibt nur ein Mensch frei (Hilfe & Support › Fernsupport), nie ein Assistent |
| `getSupportAccess` | `GET /support-access` | – | ausgeschlossen | – | Support-Zugänge sind Sache des Betreibers, nicht des Assistenten |
| `updateSupportAccess` | `PUT /support-access` | – | ausgeschlossen | – | Support-Zugänge sind Sache des Betreibers, nicht des Assistenten |
| `previewSupportBundle` | `POST /support/bundle/preview` | – | ausgeschlossen | – | Support-Paket sieht sich ein Betreiber im Browser an, bevor er es verschickt |
| `createSupportBundle` | `POST /support/bundle` | – | ausgeschlossen | – | Support-Paket lädt ein Betreiber im Browser herunter (Hilfe & Support › Support-Paket) |
| `getSupportRoute` | `GET /support/requests/route` | – | ausgeschlossen | – | Support-Anfragen stellt und beantwortet ein Mensch unter Hilfe & Support, nie ein Assistent |
| `escalateSupportRequest` | `POST /support/requests/{number}/escalate` | – | ausgeschlossen | – | An den Hersteller gibt nur der Betreiber selbst weiter, nie ein Assistent |
| `downloadSupportRequestFile` | `GET /support/requests/{number}/files/{fileId}` | – | ausgeschlossen | – | Anhänge und Support-Pakete lädt ein Mensch im Browser herunter |
| `uploadSupportRequestFile` | `POST /support/requests/{number}/files` | – | ausgeschlossen | – | Anhänge lädt ein Mensch im Browser hoch |
| `forwardSupportRequest` | `POST /support/requests/{number}/forward` | – | ausgeschlossen | – | Weitergeben entscheidet ein Mensch: was mitgeht, bestimmt die Ebene, die weitergibt |
| `releaseSupportRequestMessage` | `POST /support/requests/{number}/messages/{messageId}/release` | – | ausgeschlossen | – | Was vom Hersteller nach unten geht, entscheidet der Betreiber selbst |
| `addSupportRequestMessage` | `POST /support/requests/{number}/messages` | – | ausgeschlossen | – | Support-Anfragen stellt und beantwortet ein Mensch unter Hilfe & Support, nie ein Assistent |
| `setSupportRequestStatus` | `POST /support/requests/{number}/status` | – | ausgeschlossen | – | Support-Anfragen stellt und beantwortet ein Mensch unter Hilfe & Support, nie ein Assistent |
| `downloadSupportVendorFile` | `GET /support/requests/{number}/vendor-files/{attachmentId}` | – | ausgeschlossen | – | Anhänge des Herstellers lädt ein Mensch im Browser herunter |
| `getSupportRequest` | `GET /support/requests/{number}` | – | ausgeschlossen | – | Support-Anfragen stellt und beantwortet ein Mensch unter Hilfe & Support, nie ein Assistent |
| `listSupportRequests` | `GET /support/requests` | – | ausgeschlossen | – | Support-Anfragen stellt und beantwortet ein Mensch unter Hilfe & Support, nie ein Assistent |
| `createSupportRequest` | `POST /support/requests` | – | ausgeschlossen | – | Support-Anfragen stellt und beantwortet ein Mensch unter Hilfe & Support, nie ein Assistent |
| `getSupportStatus` | `GET /support/status` | `get_support_status` | lesen (automatisch) | – | Status und Diagnose des Servers (Datenbank, Lizenz- und Update-Server, Speicher) |
| `getVendorSupport` | `GET /support/vendor` | – | ausgeschlossen | – | Weitergaben an den Hersteller sind Sache des Betreibers, nicht des Assistenten |
| `recordViewEvent` | `POST /view-sessions/current/events` | – | ausgeschlossen | – | Protokoll der übernommenen Ansicht eines Menschen |
| `explainViewPermissions` | `GET /view-sessions/current/explain` | – | ausgeschlossen | – | Support-Werkzeug der übernommenen Ansicht eines Menschen |
| `extendCurrentViewSession` | `POST /view-sessions/current/extend` | – | ausgeschlossen | – | Gehört zur übernommenen Ansicht eines Menschen |
| `sendVendorNote` | `POST /view-sessions/current/note` | – | ausgeschlossen | – | Notiz des Hersteller-Supports in seiner Fernsupport-Ansicht |
| `endCurrentViewSession` | `DELETE /view-sessions/current` | – | ausgeschlossen | – | Gehört zur übernommenen Ansicht eines Menschen |
| `getCurrentViewSession` | `GET /view-sessions/current` | – | ausgeschlossen | – | Gehört zur übernommenen Ansicht eines Menschen |
| `getViewTargets` | `GET /view-sessions/targets` | – | ausgeschlossen | – | Dialog „Ansicht übernehmen“ eines Menschen |
| `endViewSession` | `DELETE /view-sessions/{viewId}` | – | ausgeschlossen | – | Support-Zugänge sind Sache des Betreibers, nicht des Assistenten |
| `listViewSessions` | `GET /view-sessions` | – | ausgeschlossen | – | Support-Zugänge sind Sache des Betreibers, nicht des Assistenten |
| `startViewSession` | `POST /view-sessions` | – | ausgeschlossen | – | Ansicht übernehmen startet nur ein Mensch in seiner Anmeldesitzung, nie ein Assistent |

### swarm

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `removeSwarmConfig` | `DELETE /environments/{envId}/swarm/configs/{objectId}` | – | ausgeschlossen | – | Configs verwaltet ein Mensch auf der Seite Configs & Secrets |
| `listSwarmConfigs` | `GET /environments/{envId}/swarm/configs` | – | ausgeschlossen | – | Configs verwaltet ein Mensch auf der Seite Configs & Secrets |
| `createSwarmConfig` | `POST /environments/{envId}/swarm/configs` | – | ausgeschlossen | – | Inhalte von Configs können Secrets enthalten: nur Menschen |
| `listSwarmNetworks` | `GET /environments/{envId}/swarm/networks` | – | ausgeschlossen | – | Overlay-Netze verwaltet ein Mensch auf der Seite Netzwerke; Stacks bringen ihre Netze in der Compose-Datei mit |
| `createSwarmNetwork` | `POST /environments/{envId}/swarm/networks` | – | ausgeschlossen | – | Overlay-Netze verwaltet ein Mensch auf der Seite Netzwerke; Stacks bringen ihre Netze in der Compose-Datei mit |
| `updateSwarmNode` | `PATCH /environments/{envId}/swarm/nodes/{nodeId}` | `swarm_node_availability` | Freigabe | mittel | Verfügbarkeit eines Swarm-Nodes ändern |
| `listSwarmNodes` | `GET /environments/{envId}/swarm/nodes` | `swarm_list_nodes` | lesen (automatisch) | – | Swarm-Nodes auflisten |
| `removeSwarmSecret` | `DELETE /environments/{envId}/swarm/secrets/{objectId}` | – | ausgeschlossen | – | Secrets verwaltet ein Mensch auf der Seite Configs & Secrets |
| `listSwarmSecrets` | `GET /environments/{envId}/swarm/secrets` | – | ausgeschlossen | – | Secrets verwaltet ein Mensch auf der Seite Configs & Secrets |
| `createSwarmSecret` | `POST /environments/{envId}/swarm/secrets` | – | ausgeschlossen | – | Secret-Werte erreichen nie ein Modell |
| `swarmServiceAction` | `POST /environments/{envId}/swarm/services/{serviceId}/actions` | `swarm_service_restart`, `swarm_service_rollback`, `swarm_service_scale`, `swarm_service_update_image` | Freigabe | mittel | Tasks eines Swarm-Services neu starten; Swarm-Service zurückrollen; Swarm-Service skalieren; Image eines Swarm-Services aktualisieren |
| `getSwarmServiceLogs` | `GET /environments/{envId}/swarm/services/{serviceId}/logs` | `swarm_service_logs` | lesen (automatisch) | – | Logs eines Swarm-Services |
| `removeSwarmService` | `DELETE /environments/{envId}/swarm/services/{serviceId}` | `swarm_service_remove` | Freigabe (kritisch) | hoch | Swarm-Service entfernen |
| `getSwarmService` | `GET /environments/{envId}/swarm/services/{serviceId}` | `swarm_get_service` | lesen (automatisch) | – | Swarm-Service mit Tasks |
| `listSwarmServices` | `GET /environments/{envId}/swarm/services` | `swarm_list_services` | lesen (automatisch) | – | Swarm-Services auflisten |
| `createSwarmService` | `POST /environments/{envId}/swarm/services` | – | ausgeschlossen | – | Services legt der Assistent über swarm_stack_deploy an (Compose-Datei, im Plan als Diff prüfbar) |
| `removeSwarmStack` | `DELETE /environments/{envId}/swarm/stacks/{stackName}` | `swarm_stack_remove` | Freigabe (kritisch) | hoch | Swarm-Stack entfernen |
| `getSwarmStack` | `GET /environments/{envId}/swarm/stacks/{stackName}` | `swarm_get_stack` | lesen (automatisch) | – | Swarm-Stack mit Compose-Datei |
| `deploySwarmStack` | `PUT /environments/{envId}/swarm/stacks/{stackName}` | `swarm_stack_deploy` | Freigabe | mittel | Swarm-Stack deployen |
| `listSwarmStacks` | `GET /environments/{envId}/swarm/stacks` | `swarm_list_stacks` | lesen (automatisch) | – | Swarm-Stacks auflisten |
| `getSwarmInfo` | `GET /environments/{envId}/swarm` | – | ausgeschlossen | – | Kopfdaten des Swarms: list_environments liefert sie im Feld swarm |

### system

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `getSystemHealth` | `GET /system/health` | `get_system_health` | lesen (automatisch) | – | Zustand des Servers |
| `getSystemInfo` | `GET /system/info` | `get_system_info` | lesen (automatisch) | – | Server-Version und Laufzeit |

### tenants

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `switchTenant` | `PUT /auth/me/tenant` | – | ausgeschlossen | – | Mandant der Sitzung eines Menschen; der Assistent bleibt im Mandanten seines Tokens |
| `createSubTenantUser` | `POST /provider/sub-tenants/{tenantId}/users` | – | ausgeschlossen | – | Benutzer anlegen ändert den Zugriff; das tun nur Menschen |
| `updateSubTenant` | `PATCH /provider/sub-tenants/{tenantId}` | – | ausgeschlossen | – | Provider-Verwaltung bleibt bei den Provider-Admins (0.6.0), noch ohne Assistent |
| `createSubTenant` | `POST /provider/sub-tenants` | – | ausgeschlossen | – | Provider-Verwaltung bleibt bei den Provider-Admins (0.6.0), noch ohne Assistent |
| `getProviderOverview` | `GET /provider` | – | ausgeschlossen | – | Provider-Verwaltung bleibt bei den Provider-Admins (0.6.0), noch ohne Assistent |
| `checkTenantAddresses` | `POST /tenant-addresses/check` | `tenant_address_check` | lesen (automatisch) | – | Eigene IPs prüfen |
| `deleteTenantAddress` | `DELETE /tenant-addresses/{addressId}` | `tenant_address_delete` | Freigabe | mittel | Eigene IP entfernen |
| `updateTenantAddress` | `PATCH /tenant-addresses/{addressId}` | `tenant_address_update` | Freigabe | mittel | Eigene IP umhängen |
| `listTenantAddresses` | `GET /tenant-addresses` | `tenant_address_list` | lesen (automatisch) | – | Eigene IPs der Mandanten |
| `createTenantAddress` | `POST /tenant-addresses` | `tenant_address_create` | Freigabe | mittel | Eigene IP zuweisen |
| `assignTenantHost` | `PUT /tenants/{tenantId}/hosts/{envId}` | `tenant_assign_host` | Freigabe (kritisch) | hoch | Host zuweisen |
| `listTenantUsers` | `GET /tenants/{tenantId}/users` | `tenant_users` | lesen (automatisch) | – | Benutzer eines Mandanten |
| `createTenantUser` | `POST /tenants/{tenantId}/users` | – | ausgeschlossen | – | Neue Benutzer brauchen ein Passwort: legt ein Mensch an |
| `deleteTenant` | `DELETE /tenants/{tenantId}` | `tenant_delete` | Freigabe (kritisch) | hoch | Mandant löschen |
| `getTenant` | `GET /tenants/{tenantId}` | `tenant_get` | lesen (automatisch) | – | Mandant |
| `updateTenant` | `PATCH /tenants/{tenantId}` | `tenant_update` | Freigabe (kritisch) | hoch | Mandant ändern |
| `listTenants` | `GET /tenants` | `tenant_list` | lesen (automatisch) | – | Mandanten |
| `createTenant` | `POST /tenants` | `tenant_create` | Freigabe | mittel | Mandant anlegen |

### tokens

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `revokeToken` | `DELETE /api-tokens/{tokenId}` | – | ausgeschlossen | – | Token-Verwaltung bleibt Menschen vorbehalten |
| `listAllTokens` | `GET /api-tokens` | – | ausgeschlossen | – | Token-Verwaltung bleibt Menschen vorbehalten |
| `revokeOwnToken` | `DELETE /auth/tokens/{tokenId}` | – | ausgeschlossen | – | Tokens für sich selbst: nie durch den Assistenten |
| `listOwnTokens` | `GET /auth/tokens` | – | ausgeschlossen | – | Tokens für sich selbst: nie durch den Assistenten |
| `createOwnToken` | `POST /auth/tokens` | – | ausgeschlossen | – | Tokens für sich selbst: nie durch den Assistenten (das Token wäre ein Secret für das Modell) |
| `revokeOAuthGrant` | `DELETE /oauth/grants/{grantId}` | – | ausgeschlossen | – | Verbundene OAuth-Clients sind Zugänge: nur Menschen verwalten sie |
| `listOAuthGrants` | `GET /oauth/grants` | – | ausgeschlossen | – | Verbundene OAuth-Clients sind Zugänge: nur Menschen verwalten sie |
| `approveOAuthRequest` | `POST /oauth/requests/{requestId}/approve` | – | ausgeschlossen | – | OAuth-Zustimmung bleibt Menschen vorbehalten |
| `denyOAuthRequest` | `POST /oauth/requests/{requestId}/deny` | – | ausgeschlossen | – | OAuth-Zustimmung bleibt Menschen vorbehalten |
| `getOAuthRequest` | `GET /oauth/requests/{requestId}` | – | ausgeschlossen | – | OAuth-Zustimmung ist ein Schritt der Weboberfläche für Menschen |
| `revokeServiceAccountToken` | `DELETE /service-accounts/{userId}/tokens/{tokenId}` | – | ausgeschlossen | – | Token-Verwaltung bleibt Menschen vorbehalten |
| `listServiceAccountTokens` | `GET /service-accounts/{userId}/tokens` | – | ausgeschlossen | – | Token-Verwaltung bleibt Menschen vorbehalten |
| `createServiceAccountToken` | `POST /service-accounts/{userId}/tokens` | – | ausgeschlossen | – | Ein neues Token wäre ein Secret für das Modell |
| `deleteServiceAccount` | `DELETE /service-accounts/{userId}` | – | ausgeschlossen | – | Dienstkonten: nur Menschen |
| `getServiceAccount` | `GET /service-accounts/{userId}` | `get_service_account` | lesen (automatisch) | – | Dienstkonto |
| `updateServiceAccount` | `PATCH /service-accounts/{userId}` | – | ausgeschlossen | – | Rolle und Sperre von Dienstkonten (auch dem des Assistenten): nur Menschen |
| `listServiceAccounts` | `GET /service-accounts` | `list_service_accounts` | lesen (automatisch) | – | Dienstkonten |
| `createServiceAccount` | `POST /service-accounts` | – | ausgeschlossen | – | Dienstkonten sind Zugänge: nur Menschen legen sie an |

### users

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `listUserApprovalDecisions` | `GET /users/{userId}/approvals` | `list_user_approval_decisions` | lesen (automatisch) | – | Freigaben einer Person |
| `getUserAvatar` | `GET /users/{userId}/avatar` | – | ausgeschlossen | – | Bilddatei für die Oberfläche |
| `unlinkUserIdentity` | `DELETE /users/{userId}/identities/{identityId}` | – | ausgeschlossen | – | Verknüpfung externer Konten ist Anmeldung: nur Menschen |
| `listUserIdentities` | `GET /users/{userId}/identities` | `list_user_identities` | lesen (automatisch) | – | Externe Konten eines Benutzers |
| `linkUserIdentity` | `POST /users/{userId}/identities` | – | ausgeschlossen | – | Verknüpfung externer Konten ist Anmeldung: nur Menschen |
| `resendUserInvitation` | `POST /users/{userId}/invitation` | – | ausgeschlossen | – | Einladungen gehen an E-Mail-Adressen, die der Assistent nicht sieht: sendet ein Mensch |
| `deleteUser` | `DELETE /users/{userId}` | `user_delete` | Freigabe (kritisch) | kritisch | Benutzer löschen |
| `getUser` | `GET /users/{userId}` | `get_user` | lesen (automatisch) | – | Benutzer |
| `updateUser` | `PATCH /users/{userId}` | `user_update` | Freigabe (kritisch) | hoch | Benutzer ändern |
| `listUsers` | `GET /users` | `list_users` | lesen (automatisch) | – | Benutzer |
| `createUser` | `POST /users` | – | ausgeschlossen | – | Neue Benutzer (E-Mail-Adresse als Anmeldename, Einladung oder Passwort) legt ein Mensch an |

### vault

| Operation | Methode und Pfad | Werkzeug | Stufe | Risiko | Hinweis |
|---|---|---|---|---|---|
| `getVaultReferences` | `GET /vault/{entryId}/references` | `get_vault_references` | lesen (automatisch) | – | Verwendung eines Tresor-Eintrags |
| `rotateVaultEntry` | `POST /vault/{entryId}/rotate` | – | ausgeschlossen | – | Neue Tresor-Werte trägt nur ein Mensch ein |
| `testVaultEntry` | `POST /vault/{entryId}/test` | – | ausgeschlossen | – | Nutzt den gespeicherten Wert; kommt mit den KI-Werkzeugen des Tresors (Phase 2) |
| `listVaultUsage` | `GET /vault/{entryId}/usage` | `list_vault_usage` | lesen (automatisch) | – | Nutzungsprotokoll eines Tresor-Eintrags |
| `deleteVaultEntry` | `DELETE /vault/{entryId}` | – | ausgeschlossen | – | Tresor-Einträge löscht nur ein Mensch (0.8.0: auch der eingebaute Assistent nie, im Werkzeug und im API-Handler gesperrt) |
| `getVaultEntry` | `GET /vault/{entryId}` | `get_vault_entry` | lesen (automatisch) | – | Tresor-Eintrag |
| `updateVaultEntry` | `PATCH /vault/{entryId}` | `vault_entry_set_value` | Freigabe | mittel | Tresor-Wert speichern |
| `listVault` | `GET /vault` | `list_vault_entries` | lesen (automatisch) | – | Tresor-Einträge |
| `createVaultEntry` | `POST /vault` | `vault_entry_create` | Freigabe | mittel | Tresor-Eintrag anlegen |

## Werkzeuge ohne eigene Operation

- `app_publish_dns` – Subdomain beim DNS-Anbieter anlegen
- `app_publish_verify` – Adresse der App prüfen
- `assistant_backup` – Backup vor Änderungen
- `domains_certificates` – Zertifikate einer Domain
- `domains_compose` – Host-Ports aus compose.yaml entfernen
- `domains_routes` – Routen einer Domain in GateControl
- `domains_verify` – Adressen einer Domain testen
- `four_eyes_deploy` – Deploy nach Vier-Augen-Freigabe
- `four_eyes_restore` – Wiederherstellung nach Vier-Augen-Freigabe
- `four_eyes_stack_action` – Stack-Aktion nach Vier-Augen-Freigabe
- `github.branch.create` – GitHub-Branch anlegen
- `github.file.read` – GitHub-Datei
- `github.file.update` – Datei auf GitHub ändern
- `github.pull_request.create` – Pull Request anlegen
- `github.pull_request.open` – Pull Request öffnen
- `github.pull_request.status` – Pull-Request-Status
- `github.repo.read` – GitHub-Repositories
- `host_terminal_unlock` – Host-Terminal freigeben
- `human_step` – Schritt für einen Menschen
- `k8s_get_pod_logs` – Pod-Logs
- `stack_redeploy` – Stack neu ausrollen
- `stack_verify` – Healthchecks prüfen
- `vault_read` – Tresor-Eintrag lesen

## Summe

631 Operationen: 348 mit Werkzeug, 283 ausgeschlossen. 377 Werkzeuge.
