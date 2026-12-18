export interface Crumb {
	label: string;
	href?: string;
}

class Breadcrumbs {
	items = $state<Crumb[]>([]);
	/**
	 * Leading crumbs set by a section layout, e.g. "Einstellungen / Mandant „Standard“" (0.6.0);
	 * the pages inside keep setting their own trail after it.
	 */
	prefix = $state<Crumb[]>([]);
	/** Prefix and page trail as shown in the top bar. */
	get all(): Crumb[] {
		return [...this.prefix, ...this.items];
	}
}

/** Breadcrumb trail shown in the top bar; each page sets its own trail. */
export const breadcrumbs = new Breadcrumbs();

/** Call from a page's script: keeps the trail in sync with reactive labels. */
export function useBreadcrumbs(get: () => Crumb[]) {
	$effect(() => {
		breadcrumbs.items = get();
	});
}

/** Call from a section layout: puts `get()` in front of every trail inside the section. */
export function useCrumbPrefix(get: () => Crumb[]) {
	$effect(() => {
		breadcrumbs.prefix = get();
		return () => {
			breadcrumbs.prefix = [];
		};
	});
}
