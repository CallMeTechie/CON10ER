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
	/** Ends the borrowed view (the bar shows a button when set). */
	end?: () => void;
}

class ViewFrameState {
	current = $state<ViewFrame | undefined>();
}

export const viewFrame = new ViewFrameState();
