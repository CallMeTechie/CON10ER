import { getLocale, m } from '#lib/i18n.ts';

/** "heute 03:10" for tables, "heute um 03:10 Uhr" for sentences. */
export function backupWhen(at: string, sentence = false): string {
	const d = new Date(at);
	if (Number.isNaN(d.getTime())) return '–';
	const locale = getLocale() === 'en' ? 'en-GB' : 'de-DE';
	const time = d.toLocaleTimeString(locale, { hour: '2-digit', minute: '2-digit' });
	const day = (x: Date) => new Date(x.getFullYear(), x.getMonth(), x.getDate()).getTime();
	const days = Math.round((day(new Date()) - day(d)) / 86_400_000);
	if (days === 0) return sentence ? m.cloud_when_today_at({ time }) : m.cloud_when_today({ time });
	if (days === 1)
		return sentence ? m.cloud_when_yesterday_at({ time }) : m.cloud_when_yesterday({ time });
	const date = d.toLocaleDateString(locale, { day: '2-digit', month: '2-digit' });
	return sentence ? m.cloud_when_date_at({ date, time }) : m.cloud_when_date({ date, time });
}
