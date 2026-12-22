import type { components } from './api/schema';

type Schemas = components['schemas'];

/**
 * Whether CON10ER stopped the container itself, because the subscription of CON10ER Cloud ended
 * or a payment is open. Its exit code (often 137 or 143) is no error then.
 */
export function heldBy(
	stacks: Pick<Schemas['StackSummary'], 'name' | 'hold'>[] | undefined
): (c: Pick<Schemas['ContainerSummary'], 'stack' | 'state'>) => boolean {
	const held = new Set((stacks ?? []).filter((s) => s.hold).map((s) => s.name));
	return (c) => c.state !== 'running' && !!c.stack && held.has(c.stack);
}
