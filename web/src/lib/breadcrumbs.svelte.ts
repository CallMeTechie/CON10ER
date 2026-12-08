export interface Crumb {
	label: string;
	href?: string;
}

class Breadcrumbs {
	items = $state<Crumb[]>([]);
}

/** Breadcrumb trail shown in the top bar; each page sets its own trail. */
export const breadcrumbs = new Breadcrumbs();

/** Call from a page's script: keeps the trail in sync with reactive labels. */
export function useBreadcrumbs(get: () => Crumb[]) {
	$effect(() => {
		breadcrumbs.items = get();
	});
}
