import { untrack } from 'svelte';

/**
 * Runs `init` each time a dialog opens, and only then.
 *
 * `init` runs untracked: props and polled page data it reads (a stack, a user,
 * a list of hosts) do not re-run it. Pages refresh their data every few seconds
 * and hand new objects to the dialog; a plain `$effect` that reads them would
 * reset what the user is typing on every refresh. `isOpen` may combine `open`
 * with other conditions (`open && !!user`): only a change of its result counts.
 * Must be called during component initialisation.
 */
export function onOpen(isOpen: () => boolean, init: () => void): void {
	const opened = $derived(isOpen());
	$effect(() => {
		if (opened) untrack(init);
	});
}
