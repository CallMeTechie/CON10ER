import { m } from '#lib/i18n.ts';
import type { Permission } from '#lib/session.svelte.ts';
import type {
	ContainerAction,
	ContainerHealth,
	ContainerSummary,
	PortMapping
} from '#lib/api/client.ts';

/** Visual tone of a status chip; see docs/brand.md, "Statuszuordnung Container". */
export type Tone = 'ok' | 'info' | 'warn' | 'error' | 'neutral';

/** Exit code parsed from Docker's status text, e.g. "Exited (137) 2 hours ago". */
export function exitCodeOf(c: Pick<ContainerSummary, 'status'>): number | undefined {
	const match = /\((\d+)\)/.exec(c.status);
	return match ? Number(match[1]) : undefined;
}

export function stateTone(c: Pick<ContainerSummary, 'state' | 'status'>): Tone {
	switch (c.state) {
		case 'running':
			return 'ok';
		case 'created':
		case 'paused':
			return 'info';
		case 'restarting':
			return 'warn';
		case 'dead':
			return 'error';
		case 'exited':
			return (exitCodeOf(c) ?? 0) === 0 ? 'neutral' : 'error';
		default:
			return 'neutral';
	}
}

export function stateLabel(c: Pick<ContainerSummary, 'state' | 'status'>): string {
	switch (c.state) {
		case 'running':
			return m.state_running();
		case 'created':
			return m.state_created();
		case 'paused':
			return m.state_paused();
		case 'restarting':
			return m.state_restarting();
		case 'removing':
			return m.state_removing();
		case 'dead':
			return m.state_dead();
		case 'exited': {
			const code = exitCodeOf(c);
			return code && code !== 0 ? m.state_exited_code({ code }) : m.state_exited();
		}
		default:
			return c.state;
	}
}

export function healthTone(h: ContainerHealth): Tone {
	return h === 'healthy'
		? 'ok'
		: h === 'unhealthy'
			? 'warn'
			: h === 'starting'
				? 'info'
				: 'neutral';
}

export function healthLabel(h: ContainerHealth): string {
	switch (h) {
		case 'healthy':
			return m.health_healthy();
		case 'unhealthy':
			return m.health_unhealthy();
		case 'starting':
			return m.health_starting();
		default:
			return m.health_none();
	}
}

export type StateFilter = 'all' | 'running' | 'stopped' | 'paused' | 'problem';

export function isProblem(c: ContainerSummary): boolean {
	const tone = stateTone(c);
	return tone === 'error' || tone === 'warn' || c.health === 'unhealthy';
}

export function matchesState(c: ContainerSummary, f: StateFilter): boolean {
	switch (f) {
		case 'all':
			return true;
		case 'running':
			return c.state === 'running';
		case 'stopped':
			return c.state === 'exited' || c.state === 'created' || c.state === 'dead';
		case 'paused':
			return c.state === 'paused';
		case 'problem':
			return isProblem(c);
	}
}

/** Permission each container action needs. */
export const actionPermission: Record<ContainerAction | 'remove', Permission> = {
	start: 'container:start',
	stop: 'container:stop',
	restart: 'container:restart',
	kill: 'container:kill',
	pause: 'container:pause',
	unpause: 'container:pause',
	remove: 'container:remove'
};

/** Whether an action makes sense in the container's current state. */
export function actionApplies(
	action: ContainerAction | 'remove',
	c: Pick<ContainerSummary, 'state' | 'protected'>
): boolean {
	const running = c.state === 'running' || c.state === 'restarting';
	switch (action) {
		case 'start':
			return c.state === 'exited' || c.state === 'created' || c.state === 'dead';
		case 'stop':
		case 'kill':
			return !c.protected && (running || c.state === 'paused');
		case 'restart':
			return running || c.state === 'exited' || c.state === 'created';
		case 'pause':
			return !c.protected && c.state === 'running';
		case 'unpause':
			return c.state === 'paused';
		case 'remove':
			return !c.protected;
	}
}

export function actionLabel(action: ContainerAction | 'remove'): string {
	switch (action) {
		case 'start':
			return m.action_start();
		case 'stop':
			return m.action_stop();
		case 'restart':
			return m.action_restart();
		case 'kill':
			return m.action_kill();
		case 'pause':
			return m.action_pause();
		case 'unpause':
			return m.action_unpause();
		case 'remove':
			return m.action_remove();
	}
}

export function actionDoneLabel(action: ContainerAction, name: string): string {
	switch (action) {
		case 'start':
			return m.toast_started({ name });
		case 'stop':
			return m.toast_stopped({ name });
		case 'restart':
			return m.toast_restarted({ name });
		case 'kill':
			return m.toast_killed({ name });
		case 'pause':
			return m.toast_paused({ name });
		case 'unpause':
			return m.toast_unpaused({ name });
	}
}

/** "8080→80/tcp", one entry per mapping; IPv4/IPv6 duplicates are merged. */
export function formatPorts(ports: PortMapping[]): string[] {
	const seen = new Set<string>();
	const out: string[] = [];
	const sorted = [...ports].sort(
		(a, b) => (a.publicPort ?? 0) - (b.publicPort ?? 0) || a.privatePort - b.privatePort
	);
	for (const p of sorted) {
		const text = p.publicPort
			? `${p.publicPort}→${p.privatePort}/${p.type}`
			: `${p.privatePort}/${p.type}`;
		if (!seen.has(text)) {
			seen.add(text);
			out.push(text);
		}
	}
	return out;
}

export function shortId(id: string): string {
	return id.slice(0, 12);
}
