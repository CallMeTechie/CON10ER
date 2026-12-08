/**
 * Step-up: sensitive actions need a second factor confirmed within the last five
 * minutes. The server answers `step_up_required`; the step-up dialog (mounted once in
 * the app layout) asks for a code or security key, and the action is retried once.
 */
import { ApiFailure } from '#lib/api/client.ts';
import { m } from '#lib/i18n.ts';

class StepUpStore {
	/** Whether the dialog is shown. */
	open = $state(false);
	/** Optional explanation of what is being confirmed. */
	reason = $state('');
	/** Increases with every new request, so the dialog knows when to open. */
	seq = $state(0);

	#pending: Promise<boolean> | undefined;
	#resolve: ((ok: boolean) => void) | undefined;

	/** Opens the dialog; resolves true once the second factor was confirmed. */
	request(reason = ''): Promise<boolean> {
		if (this.#pending) return this.#pending;
		this.reason = reason;
		this.open = true;
		this.seq++;
		this.#pending = new Promise<boolean>((resolve) => (this.#resolve = resolve));
		return this.#pending;
	}

	/** Called by the dialog when it closes; later calls without a request do nothing. */
	finish(ok: boolean) {
		if (!this.#pending) return;
		const resolve = this.#resolve;
		this.#pending = undefined;
		this.#resolve = undefined;
		this.open = false;
		resolve?.(ok);
	}
}

export const stepUp = new StepUpStore();

/** Thrown when the user closes the step-up dialog without confirming. */
export class StepUpCancelled extends Error {
	constructor() {
		super(m.stepup_cancelled());
		this.name = 'StepUpCancelled';
	}
}

export function isStepUpRequired(err: unknown): boolean {
	return err instanceof ApiFailure && err.code === 'step_up_required';
}

/**
 * Runs `action`; if the server demands a fresh second factor, asks for it and runs the
 * action once more. Throws StepUpCancelled if the user cancels.
 */
export async function withStepUp<T>(action: () => Promise<T>, reason = ''): Promise<T> {
	try {
		return await action();
	} catch (err) {
		if (!isStepUpRequired(err)) throw err;
		if (!(await stepUp.request(reason))) throw new StepUpCancelled();
		return await action();
	}
}
