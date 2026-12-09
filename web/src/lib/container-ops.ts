import { api, call, errorMessage, type ContainerAction } from '#lib/api/client.ts';
import { actionDoneLabel, actionLabel } from '#lib/containers.ts';
import { m } from '#lib/i18n.ts';
import { toasts } from '#lib/toast.svelte.ts';

interface Target {
	id: string;
	name: string;
}

/** Runs a container action and reports the outcome as a toast. */
export async function runAction(
	envId: string,
	c: Target,
	action: ContainerAction,
	quiet = false
): Promise<boolean> {
	try {
		await call(
			api.POST('/environments/{envId}/containers/{containerId}/actions/{action}', {
				params: { path: { envId, containerId: c.id, action } }
			})
		);
		if (!quiet) toasts.success(actionDoneLabel(action, c.name));
		return true;
	} catch (err) {
		if (!quiet) {
			toasts.error(
				m.toast_action_failed({ action: actionLabel(action), name: c.name }),
				errorMessage(err)
			);
		}
		return false;
	}
}

/** Runs one action on many containers and reports a single summary toast. */
export async function runBulkAction(
	envId: string,
	targets: Target[],
	action: ContainerAction,
	skipped: number
): Promise<void> {
	const results = await Promise.all(targets.map((c) => runAction(envId, c, action, true)));
	const ok = results.filter(Boolean).length;
	const failed = results.length - ok;
	const detail = [
		failed > 0 ? m.bulk_failed_detail({ count: failed }) : '',
		skipped > 0 ? m.bulk_skipped_detail({ count: skipped }) : ''
	]
		.filter(Boolean)
		.join(' · ');
	const title = m.bulk_done({ action: actionLabel(action), ok, total: targets.length + skipped });
	if (failed > 0) toasts.error(title, detail);
	else toasts.success(title, detail || undefined);
}

export async function removeContainer(
	envId: string,
	c: Target,
	opts: { force: boolean; volumes: boolean }
): Promise<boolean> {
	try {
		await call(
			api.DELETE('/environments/{envId}/containers/{containerId}', {
				params: { path: { envId, containerId: c.id }, query: opts }
			})
		);
		toasts.success(m.toast_removed({ name: c.name }));
		return true;
	} catch (err) {
		toasts.error(m.toast_remove_failed({ name: c.name }), errorMessage(err));
		return false;
	}
}

/** Compose labels that tie a container to a stack service. */
export function composeService(labels: Record<string, string> | undefined): string | undefined {
	return labels?.['com.docker.compose.service'] || undefined;
}

/**
 * Recreates stack services through Compose (optionally pulling newer images)
 * and waits for the operation to finish. Returns whether it succeeded.
 */
export async function recreateServices(
	stackId: string,
	services: string[],
	pull: boolean
): Promise<boolean> {
	let op = await call(
		api.POST('/stacks/{stackId}/actions/{action}', {
			params: { path: { stackId, action: 'recreate' } },
			body: { services, pull }
		})
	);
	const deadline = Date.now() + 10 * 60_000;
	while (op.status === 'running' && Date.now() < deadline) {
		await new Promise((r) => setTimeout(r, 1000));
		op = await call(
			api.GET('/stacks/{stackId}/operations/{operationId}', {
				params: { path: { stackId, operationId: op.id } }
			})
		);
	}
	return op.status === 'succeeded';
}
