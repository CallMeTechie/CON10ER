import { helpTargets, type HelpId } from '#lib/help.ts';

/** The docked context help panel: which handbook section it shows and from where. */
class HelpPanel {
	ref = $state('');
	/** The id of the field or page the help was opened for (marks its "?" as active). */
	source = $state('');
	open = $state(false);

	show(id: HelpId | string, ref?: string) {
		const target = ref ?? (helpTargets as Record<string, { ref: string }>)[id]?.ref ?? '';
		if (!target) return;
		if (this.open && this.source === id) {
			this.close();
			return;
		}
		this.ref = target;
		this.source = id;
		this.open = true;
	}

	close() {
		this.open = false;
		this.source = '';
	}
}

export const helpPanel = new HelpPanel();
