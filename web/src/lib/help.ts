/**
 * Context help: which handbook section explains a page or a field. Each target is a
 * reference chapter/article#anchor; a Go test (internal/handbook) checks that every
 * reference here exists in both languages, so keep one target per line.
 */

export const helpTargets = {
	// Hosts
	'hosts.add': { ref: 'hosts/agent#hinzufuegen' },
	'hosts.add.name': { ref: 'hosts/agent#name' },
	'hosts.add.command': { ref: 'hosts/agent#befehl' },
	'hosts.add.kind': { ref: 'hosts/docker#weitere-hosts' },
	'hosts.add.tcp': { ref: 'hosts/docker-tcp#verbinden' },
	'hosts.add.tcp.daemon': { ref: 'hosts/docker-tcp#daemon' },
	'hosts.add.tcp.tls': { ref: 'hosts/docker-tcp#zertifikate' },
	'hosts.add.podman': { ref: 'hosts/podman#verbindung' },
	'hosts.add.podman.agent': { ref: 'hosts/podman#agent' },
	'hosts.add.podman.socket': { ref: 'hosts/podman#socket' },
	'hosts.add.podman.tcp': { ref: 'hosts/podman#tcp' },
	'hosts.edit.connection': { ref: 'hosts/docker-tcp#erneuern' },
	'hosts.add.swarm': { ref: 'hosts/swarm#verbinden' },
	'hosts.add.swarm.agent': { ref: 'hosts/swarm#agent' },
	'hosts.add.swarm.socket': { ref: 'hosts/swarm#socket' },
	'hosts.add.swarm.tcp': { ref: 'hosts/swarm#tcp' },
	'hosts.labels': { ref: 'hosts/labels#labels' },
	'hosts.add.k8s.auth': { ref: 'hosts/kubernetes#anmeldung' },
	'hosts.add.k8s.server': { ref: 'hosts/kubernetes#api-server' },
	'hosts.add.k8s.ca': { ref: 'hosts/kubernetes#ca' },
	'hosts.add.k8s.token': { ref: 'hosts/kubernetes#token' },
	'hosts.add.k8s.kubeconfig': { ref: 'hosts/kubernetes#kubeconfig' },
	'hosts.add.k8s.scope': { ref: 'hosts/kubernetes#reichweite' },
	// Backups
	'backups.target': { ref: 'backups/ziele' },
	'backups.target.type': { ref: 'backups/ziele#arten' },
	'backups.target.sftp': { ref: 'backups/ziele#sftp' },
	'backups.target.key': { ref: 'backups/ziele#schluessel' },
	'backups.target.hostkey': { ref: 'backups/ziele#host-schluessel' },
	'backups.target.password': { ref: 'backups/ziele#passwort' },
	// Vulnerabilities
	'scans.policies': { ref: 'schwachstellen/richtlinien' },
	'scans.policies.action': { ref: 'schwachstellen/richtlinien#aktionen' },
	'scans.policies.scope': { ref: 'schwachstellen/richtlinien#geltung' },
	'scans.exceptions': { ref: 'schwachstellen/ausnahmen' },
	registries: { ref: 'schwachstellen/registries' },
	'registries.scope': { ref: 'schwachstellen/registries#geltung' },
	// Swarm
	'swarm.nodes.availability': { ref: 'hosts/swarm#nodes' },
	'swarm.services.update': { ref: 'swarm/services#update-status' },
	'swarm.services.change': { ref: 'swarm/services#aendern' },
	'swarm.stacks.deploy': { ref: 'swarm/stacks#deployen' },
	'swarm.networks': { ref: 'swarm/configs-und-secrets#netzwerke' },
	'swarm.secrets': { ref: 'swarm/configs-und-secrets#secrets' },
	// Stacks
	'stacks.deploy': { ref: 'stacks/deploy-und-rollback#deploy' },
	'stacks.deploy.pull': { ref: 'stacks/deploy-und-rollback#images-laden' },
	'stacks.deploy.scan': { ref: 'schwachstellen/richtlinien#beim-deploy' },
	// Assistant
	'assistant.settings': { ref: 'assistent/einstellungen' },
	'assistant.settings.provider': { ref: 'assistent/chat#einrichten' },
	'assistant.settings.levels': { ref: 'assistent/freigaben#stufen' },
	'assistant.settings.rules': { ref: 'assistent/regeln' },
	'assistant.settings.tools': { ref: 'assistent/einstellungen#werkzeuge' },
	'assistant.settings.killswitch': { ref: 'assistent/einstellungen#not-aus' },
	'assistant.settings.mcp': { ref: 'mcp/einrichten' },
	// DNS (M28)
	'dns.way': { ref: 'dns/weg-waehlen' },
	'dns.zone': { ref: 'dns/delegation#subdomain' },
	'dns.prerequisites': { ref: 'dns/dns-server#port-53' },
	'dns.provider': { ref: 'dns/dns-server#anbieter' },
	'dns.secondary': { ref: 'dns/zweiter-nameserver' },
	'dns.test': { ref: 'dns/dns-server#test' },
	'dns.wildcard.provider': { ref: 'dns/wildcard#einrichten' },
	'dns.wildcard.token': { ref: 'dns/wildcard#token' },
	'dns.wildcard.check': { ref: 'dns/wildcard#pruefen' },
	'dns.dyndns': { ref: 'dns/dyndns' },
	// GateControl and the gateway per host
	'gc.connect': { ref: 'gatecontrol/anbinden#verbinden' },
	'gc.host': { ref: 'gatecontrol/gateway#einrichten' },
	'gc.mode': { ref: 'gatecontrol/gateway#modus' },
	'gc.pairing': { ref: 'gatecontrol/gateway#kopplung' },
	'gc.firewall': { ref: 'gatecontrol/gateway#firewall' },
	'gc.test': { ref: 'gatecontrol/gateway#test' },
	'gc.done': { ref: 'gatecontrol/gateway#danach' }
} as const satisfies Record<string, { ref: string }>;

export type HelpId = keyof typeof helpTargets;

/** Help for whole pages, used by the `?` key: the longest matching path prefix wins. */
export const pageHelp: { path: string; ref: string }[] = [
	{ path: '/', ref: 'erste-schritte/ueberblick' },
	{ path: '/containers', ref: 'container/container' },
	{ path: '/stacks', ref: 'stacks/was-ist-ein-stack' },
	{ path: '/hosts', ref: 'hosts/docker' },
	{ path: '/hosts/new', ref: 'hosts/docker#weitere-hosts' },
	{ path: '/images', ref: 'container/images' },
	{ path: '/networks', ref: 'container/images' },
	{ path: '/volumes', ref: 'container/dateien' },
	{ path: '/backups', ref: 'backups/grundlagen' },
	{ path: '/backups/complete/schedule', ref: 'backups/komplettsicherung#zeitplan' },
	{ path: '/backups/complete/partial', ref: 'backups/komplettsicherung#sichern' },
	{ path: '/backups/import', ref: 'backups/komplettsicherung#import' },
	{ path: '/scans', ref: 'schwachstellen/scans' },
	// A single scan result: reading, export and fixes (0.7.2).
	{ path: '/scans/', ref: 'schwachstellen/export' },
	{ path: '/schedules', ref: 'betrieb/zeitplaene' },
	{ path: '/jobs', ref: 'betrieb/zeitplaene' },
	{ path: '/approvals', ref: 'assistent/freigaben' },
	// Einstellungen (0.6.0): Persönlich, Mandant, Server.
	{ path: '/settings', ref: 'betrieb/konfiguration' },
	{ path: '/settings/profile', ref: 'zugriff/mein-konto' },
	{ path: '/settings/security', ref: 'zugriff/zwei-faktor' },
	{ path: '/settings/sessions', ref: 'zugriff/mein-konto' },
	{ path: '/settings/my-notifications', ref: 'zugriff/e-mail-benachrichtigungen' },
	{ path: '/settings/appearance', ref: 'zugriff/mein-konto' },
	{ path: '/settings/tokens', ref: 'zugriff/dienstkonten-und-tokens' },
	{ path: '/settings/tenant/users', ref: 'zugriff/benutzer-und-rollen' },
	{ path: '/settings/tenant/sso', ref: 'zugriff/firmenanmeldung' },
	{ path: '/settings/tenant/notifications', ref: 'betrieb/benachrichtigungen' },
	{ path: '/settings/tenant/tresor', ref: 'tresor/ueberblick' },
	{ path: '/settings/tenant/approvals', ref: 'zugriff/vier-augen' },
	{ path: '/settings/tenant/maintenance', ref: 'assistent/regeln' },
	{ path: '/settings/tenant/assistant', ref: 'assistent/einstellungen' },
	{ path: '/settings/tenant/scanning', ref: 'schwachstellen/scanner-module#buchen' },
	{ path: '/settings/tenant/address', ref: 'mandanten/eigene-ip' },
	{ path: '/settings/tenant/audit', ref: 'zugriff/audit-log' },
	{ path: '/settings/server/tenants', ref: 'mandanten/verwalten' },
	{ path: '/settings/server/cloud', ref: 'betrieb/cloud-kunden' },
	{ path: '/settings/server/login', ref: 'zugriff/oidc-ldap' },
	{ path: '/settings/server/tls', ref: 'betrieb/https' },
	{ path: '/settings/server/updates', ref: 'betrieb/update' },
	{ path: '/settings/server/license', ref: 'lizenz/eintragen' },
	{ path: '/settings/server/backup', ref: 'backups/komplettsicherung#umzug' },
	{ path: '/settings/server/network', ref: 'mandanten/eigene-ip' },
	{ path: '/settings/server/ai', ref: 'assistent/einstellungen' },
	{ path: '/settings/server/scanning', ref: 'schwachstellen/scanner-wahl' },
	{ path: '/settings/server/scan-modules', ref: 'schwachstellen/scanner-module#betreiber' },
	{ path: '/settings/server/audit', ref: 'zugriff/audit-log' },
	{ path: '/assistant', ref: 'assistent/chat' },
	{ path: '/swarm/services', ref: 'swarm/services' },
	{ path: '/swarm/stacks', ref: 'swarm/stacks' },
	{ path: '/swarm/nodes', ref: 'hosts/swarm#nodes' },
	{ path: '/swarm/networks', ref: 'swarm/configs-und-secrets#netzwerke' },
	{ path: '/swarm/configs', ref: 'swarm/configs-und-secrets' },
	{ path: '/kubernetes', ref: 'kubernetes/workloads' },
	{ path: '/kubernetes/pods', ref: 'kubernetes/workloads#pods' },
	{ path: '/kubernetes/services', ref: 'kubernetes/workloads#services' },
	{ path: '/kubernetes/config', ref: 'kubernetes/workloads#configmaps' },
	{ path: '/kubernetes/nodes', ref: 'kubernetes/workloads#nodes' },
	{ path: '/domains', ref: 'domains/routen' },
	{ path: '/domains/gatecontrol', ref: 'gatecontrol/anbinden' },
	{ path: '/domains/gatecontrol/gateway', ref: 'gatecontrol/gateway' },
	{ path: '/domains/dns', ref: 'dns/weg-waehlen' },
	{ path: '/domains/dns/new', ref: 'dns/dns-server' }
];

/** The help reference of a page, if there is one. */
export function helpForPath(pathname: string): string | undefined {
	let best: { path: string; ref: string } | undefined;
	for (const p of pageHelp) {
		const hit = p.path === '/' ? pathname === '/' : pathname.startsWith(p.path);
		if (hit && (!best || p.path.length > best.path.length)) best = p;
	}
	return best?.ref;
}
