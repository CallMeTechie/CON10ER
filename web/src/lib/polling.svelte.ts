/**
 * Runs `fn` now and then every `intervalMs` while the browser tab is visible.
 * Calls never overlap; returns a function that triggers an immediate refresh.
 * Must be called during component initialisation.
 */
export function usePolling(fn: () => Promise<void>, intervalMs: number): () => Promise<void> {
	let running: Promise<void> | undefined;

	const run = () => {
		running ??= fn().finally(() => (running = undefined));
		return running;
	};

	$effect(() => {
		void run();
		let timer: ReturnType<typeof setInterval> | undefined;
		const start = () => {
			clearInterval(timer);
			timer = setInterval(() => {
				if (document.visibilityState === 'visible') void run();
			}, intervalMs);
		};
		const onVisibility = () => {
			if (document.visibilityState === 'visible') {
				void run();
				start();
			} else {
				clearInterval(timer);
			}
		};
		start();
		document.addEventListener('visibilitychange', onVisibility);
		return () => {
			clearInterval(timer);
			document.removeEventListener('visibilitychange', onVisibility);
		};
	});

	return run;
}
