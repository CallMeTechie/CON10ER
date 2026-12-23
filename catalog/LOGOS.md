# Logos des offiziellen Katalogs

Herkunft und Lizenz jedes Logos unter `apps/<id>/logo.svg`. Die Logos sind Marken ihrer Inhaber und werden nur zur
Kennzeichnung der jeweiligen App verwendet. Abgerufen am 2026-12-18 aus den offiziellen Repositorys (Commit in
Klammern). Bearbeitung bei allen: mit svgo optimiert (Metadaten entfernt, Styles in Attribute umgewandelt), danach
`style`, `class`, `font-*`, `aria-*`, `xml:space` entfernt, damit `appcatalog.CheckSVG` sie annimmt. Die Datei gehört
nicht zum signierten Katalog.

| App | Quelle | Lizenz / Bedingungen | Anmerkung |
|---|---|---|---|
| adguard-home | https://github.com/AdguardTeam/AdGuardHome/blob/master/client_v2/public/assets/favicon.svg (88eee12451) | GPL-3.0 (Repository) | |
| audiobookshelf | https://github.com/advplyr/audiobookshelf/blob/master/client/static/icon.svg (1436f0cacc) | GPL-3.0 (Repository) | |
| dev-box | selbst gezeichnet für CON10ER | eigenes Werk des Herausgebers | neutrales Bildzeichen, keine fremde Marke |
| displix | https://github.com/CallMeTechie/displix (privat), `branding/displix-app-icon.svg` (9ff8d23) | Marke von CallMeTechie, eigenes Produkt des Herausgebers | `role` und `aria-label` entfernt |
| docker-registry | https://github.com/distribution/distribution/blob/main/distribution-logo.svg (2926406f89) | Apache-2.0 (Repository, CNCF) | Logo von CNCF Distribution |
| dozzle | https://github.com/amir20/dozzle/blob/master/assets/logo.svg (e250f8eb97) | MIT (Repository) | |
| forgejo | https://code.forgejo.org/forgejo/forgejo/raw/branch/forgejo/assets/logo.svg | CC BY-SA 4.0 (Forgejo-Logo) | `<style>` in Attribute umgewandelt |
| freshrss | https://github.com/FreshRSS/FreshRSS/blob/edge/docs/img/FreshRSS-logo.svg (85c25d23fd) | AGPL-3.0 (Repository) | nur das Bildzeichen (Schriftzug entfernt, viewBox 0 0 256 256) |
| ghost | https://github.com/TryGhost/Ghost/blob/main/clients/portal/src/images/ghost-logo-small.svg (0ca13397c7) | MIT (Repository) | |
| gitea | https://github.com/go-gitea/gitea/blob/main/public/assets/img/logo.svg (27d3d4768a) | MIT (Repository) | |
| grafana | https://github.com/grafana/grafana/blob/main/public/img/grafana_icon.svg (2cf2fc50f8) | AGPL-3.0 (Repository); Marke der Grafana Labs | |
| immich | https://github.com/immich-app/immich/blob/main/design/immich-logo.svg (32fda965b4) | AGPL-3.0 (Repository) | |
| jellyfin | https://github.com/jellyfin/jellyfin-ux/blob/master/branding/SVG/icon-transparent.svg (69a2b7b123) | CC BY-SA 4.0 (jellyfin-ux) | |
| matrix-synapse | https://github.com/matrix-org/matrix.org/blob/main/static/branding/icons/matrix-icon.svg (37f51c6d3c) | Apache-2.0 (Repository); Matrix-Markenrichtlinie (matrix.org/branding) | Matrix-Logo; Synapse hat kein eigenes |
| mealie | https://github.com/mealie-recipes/mealie/blob/mealie-next/frontend/app/components/global/AppLogo.vue (9d9ddb499d) | AGPL-3.0 (Repository); Glyphe aus Material Design Icons (Apache-2.0) | aus der Komponente nachgebaut: weiße Glyphe auf der Primärfarbe #E58325 |
| mosquitto | https://github.com/eclipse-mosquitto/mosquitto/blob/master/logo/mosquitto-logo-only.svg (bc58528197) | EPL-2.0 oder EDL-1.0 (Repository) | |
| nextcloud | https://github.com/nextcloud/server/blob/master/core/img/logo/logo.svg (9b6cb1f361) | AGPL-3.0 (Repository); Marke der Nextcloud GmbH | Original weiß; Füllung auf Nextcloud-Blau #0082C9 gesetzt |
| node-red | https://github.com/node-red/node-red/blob/main/packages/node_modules/@node-red/editor-client/src/images/node-red-256.svg (3d7a7c4b74) | Apache-2.0 (Repository); Marke der OpenJS Foundation | |
| paperless-ngx | https://github.com/paperless-ngx/paperless-ngx/blob/dev/docs/assets/logo_leaf.svg (d36a897dab) | GPL-3.0 (Repository) | |
| pihole | https://github.com/pi-hole/graphics/blob/master/Vortex/Vortex.svg (6a48f16c62) | MIT (pi-hole/graphics) | |
| postgresql | https://github.com/postgres/pgweb/blob/master/media/img/misc/Postgresql_elephant.svg (5bdfcdacb6) | PostgreSQL-Markenrichtlinie (postgresql.org/about/policies/trademarks) | Repository ohne Lizenzdatei |
| prometheus | https://github.com/prometheus/docs/blob/main/public/assets/prometheus-logo.svg (2397028e2a) | Apache-2.0 (Repository); Marke der Linux Foundation | |
| rocketchat | https://github.com/RocketChat/Rocket.Chat/blob/develop/apps/meteor/_public/images/logo/icon.svg (4aa479c947) | MIT (Repository, außerhalb ee/) | |
| stirling-pdf | https://github.com/Stirling-Tools/Stirling-PDF/blob/main/app/core/src/main/resources/static/favicon.svg (0661c06e9f) | MIT (Repository) | |
| uptime-kuma | https://github.com/louislam/uptime-kuma/blob/master/public/icon.svg (40e3957cdc) | MIT (Repository) | |
| vaultwarden | https://github.com/dani-garcia/vaultwarden/blob/main/resources/vaultwarden-icon.svg (d181d2a2c5) | AGPL-3.0 (Repository) | |
| vikunja | https://github.com/go-vikunja/vikunja/blob/main/frontend/originalMedia/images/logo.svg (69a5f97cf6) | AGPL-3.0 (frontend/LICENSE) | |
| woodpecker | https://github.com/woodpecker-ci/woodpecker/blob/main/docs/static/img/logo.svg (b2616a5983) | CC BY-SA 4.0 (docs/LICENSE) | Dark-Mode-`<style>` entfernt |
| wordpress | https://github.com/WordPress/wordpress-develop/blob/trunk/src/wp-admin/images/wordpress-logo.svg (81b3d12d2d) | GPL-2.0-or-later (Repository); WordPress-Markenrichtlinie | |

## Ohne Logo (Kürzel und Farbe)

| App | Grund |
|---|---|
| authentik | im Repository kein SVG-Logo gefunden (nur Logos fremder Anbieter) |
| bookstack | Repository enthält nur `public/logo.png`, kein SVG |
| home-assistant | Logo der Open Home Foundation: laut `home-assistant/assets/logo/README.md` ohne schriftliche Erlaubnis nicht für kommerzielle Nutzung |
| joplin | `laurent22/joplin/Assets/LICENSE`: Logos „may not be used without a permission“ |
| loki | im Repository nur PNG (`docs/sources/logo.png`) |
| mariadb | kein Logo im offiziellen Image-Repository; Marke der MariaDB Foundation, Bedingungen nicht geprüft |
| mattermost | `LICENSE.txt`: Nutzung der Marke nur mit vorheriger schriftlicher Zustimmung von Mattermost, Inc. |
| n8n | Logo-Datei steht unter der Sustainable Use License; Weitergabe in einem kommerziellen Produkt unklar |
| navidrome | im Repository nur PNG |
| redis | kein Logo im Repository; Redis-Markenrichtlinie nicht geprüft |
| homepage | im Repository nur PNG |
| wg-easy | im Repository nur PNG (`src/public/logo.png`) |
| zigbee2mqtt | in zigbee2mqtt.io nur PNG |
