import { helpTargets, type HelpId } from '#lib/help.ts';
import { assistantDock } from '#lib/assistantdock.svelte.ts';

/**
 * The context help: a handbook section next to the page, in the "Hilfe" tab of
 * the assistant dock (0.8.0). Opened from a modal dialog it opens modally on top
 * of it (everything else is inert then).
 */
class HelpPanel {
	ref = $state('');
	/** The id of the field or page the help was opened for (marks its "?" as active). */
	source = $state('');
	/** Shown as a modal dialog over another modal dialog. */
	modal = $state(false);

	get open(): boolean {
		return this.modal || (assistantDock.open && assistantDock.tab === 'help' && !!this.ref);
	}

	show(id: HelpId | string, ref?: string) {
		const target = ref ?? (helpTargets as Record<string, { ref: string }>)[id]?.ref ?? '';
		if (!target) return;
		if (this.open && this.source === id) {
			this.close();
			return;
		}
		this.ref = target;
		this.source = id;
		if (typeof document !== 'undefined' && document.querySelector('dialog:modal')) {
			this.modal = true;
			return;
		}
		assistantDock.show('help');
	}

	close() {
		if (this.modal) {
			this.modal = false;
			this.source = '';
			return;
		}
		if (assistantDock.open && assistantDock.tab === 'help') {
			if (assistantDock.openedForHelp) assistantDock.close();
			else assistantDock.tab = 'assistant';
		}
		this.source = '';
	}
}

export const helpPanel = new HelpPanel();
