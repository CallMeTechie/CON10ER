import { CircleArrowUp, CircleCheck, Clock, History, OctagonAlert, Wrench } from '@lucide/svelte';
import type { components } from './api/schema';
import type { Tone } from './containers.ts';
import { m } from './i18n.ts';

// What a scan result means ("Einordnung"): label, colour and symbol of the headline.
export type ScanAssessment = components['schemas']['ScanAssessment'];
export type Headline = components['schemas']['AssessmentHeadline'];

export function headlineLabel(h: Headline): string {
	return {
		none: m.assess_none,
		update: m.assess_update,
		check: m.assess_check,
		fix: m.assess_fix,
		now: m.assess_now,
		old: m.assess_old
	}[h]();
}

export const headlineTone: Record<Headline, Tone> = {
	none: 'ok',
	update: 'warn',
	check: 'warn',
	fix: 'warn',
	now: 'error',
	old: 'neutral'
};

export const headlineIcon = {
	none: CircleCheck,
	update: CircleArrowUp,
	check: Clock,
	fix: Wrench,
	now: OctagonAlert,
	old: History
} as const;
