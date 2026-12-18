export type ToastKind = 'success' | 'error' | 'warning' | 'info';

export interface Toast {
	id: number;
	kind: ToastKind;
	title: string;
	detail?: string;
}

class ToastStore {
	items = $state<Toast[]>([]);
	/** The last error messages, for "Was ich gerade sehe" of a support request (0.6.0). */
	recentErrors: string[] = [];
	#next = 1;

	push(
		kind: ToastKind,
		title: string,
		detail?: string,
		timeoutMs = kind === 'error' ? 8000 : 4500
	) {
		const id = this.#next++;
		if (kind === 'error')
			this.recentErrors = [...this.recentErrors.slice(-4), detail ? `${title}: ${detail}` : title];
		this.items = [...this.items.slice(-4), { id, kind, title, detail }];
		if (timeoutMs > 0) setTimeout(() => this.dismiss(id), timeoutMs);
	}

	success(title: string, detail?: string) {
		this.push('success', title, detail);
	}

	error(title: string, detail?: string) {
		this.push('error', title, detail);
	}

	dismiss(id: number) {
		this.items = this.items.filter((t) => t.id !== id);
	}
}

export const toasts = new ToastStore();
