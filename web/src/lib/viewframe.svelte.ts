/**
 * Frame of a borrowed view (0.6.0 hook for waves B and C).
 *
 * Rule of the colour code: a frame means "you are not in your own view". When an operator
 * takes over the view of a tenant, a user or a provider ("Ansicht übernehmen", wave B), or the
 * vendor's remote support works on a server (wave C), the app shell draws a frame in the colour
 * of that level and a bar above the top bar that says whose view it is and ends it. Nothing sets
 * it yet; the shell already renders it.
 */
import type { Level } from '#lib/settings-nav.ts';

export interface ViewFrame {
	/** Colour of the frame: tenant, me (a user), provider or vendor (remote support). */
	level: Level;
	/** Text of the bar, e.g. "Ansicht als Benutzerin Lena Fischer". */
	label: string;
	/** The same text in parts, some of them bold (wave B: "Du siehst CON10ER als **…**"). */
	parts?: { text: string; bold?: boolean }[];
	/** Small pills after the text: the mode and the remaining time. */
	chips?: { icon: 'eye' | 'pencil' | 'clock'; text: string }[];
	/** Buttons before "Beenden", e.g. "+15 Min" or a support tool. */
	actions?: { label: string; onclick: () => void; icon?: 'wrench' | 'mail'; solid?: boolean }[];
	/** Ends the borrowed view (the bar shows a button when set). */
	end?: () => void;
	/** Label of the end button (default "Beenden – zurück zu meiner Ansicht"). */
	endLabel?: string;
}

class ViewFrameState {
	current = $state<ViewFrame | undefined>();
}

export const viewFrame = new ViewFrameState();
