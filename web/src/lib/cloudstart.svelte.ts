/**
 * Whether the start page of CON10ER Cloud ("Was möchtest du zuerst starten?") is on the screen.
 * It opens for a workspace without a stack and then stays until the person leaves the page: the
 * first stack counts as soon as it is created, while the page still shows the passwords that are
 * shown only once.
 *
 * `tenant`: ID of the active workspace, '' where nothing may be started. `empty`: the workspace
 * has no stack. Call it while a component is created.
 */
export function startPage(tenant: () => string, empty: () => boolean): () => boolean {
	let opened = $state('');
	$effect.pre(() => {
		if (tenant() && empty()) opened = tenant();
	});
	return () => !!tenant() && (empty() || opened === tenant());
}
