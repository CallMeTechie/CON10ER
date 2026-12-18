/**
 * App templates (M33) in the web interface: the catalog, the install form and the
 * update hint at the stack. The server renders and checks everything; the UI shows
 * the parameters of a template and the preview the server returns.
 */
import type { components } from './api/schema';
import { getLocale, m } from '#lib/i18n.ts';

type S = components['schemas'];
export type AppSummary = S['AppSummary'];
export type AppDetail = S['AppDetail'];
export type AppList = S['AppList'];
export type AppParameter = S['AppParameter'];
export type AppText = S['AppText'];
export type AppCatalogSource = S['AppCatalogSource'];
export type AppCatalogSourceList = S['AppCatalogSourceList'];
export type AppCatalogSourceInput = S['AppCatalogSourceInput'];
export type AppInstallInput = S['AppInstallInput'];
export type AppInstallPreview = S['AppInstallPreview'];
export type AppInstallResult = S['AppInstallResult'];
export type AppUpdate = S['AppUpdate'];
export type StackApp = S['StackApp'];
export type AppCategory = S['AppCategory'];

/** Text of a template in the language of the interface. */
export function appText(t: AppText | undefined): string {
	if (!t) return '';
	return getLocale() === 'en' ? t.en || t.de : t.de || t.en;
}

/** Category names in the order of the filter. */
export function categoryLabel(c: string): string {
	const labels: Record<string, () => string> = {
		productivity: m.app_cat_productivity,
		communication: m.c40_cat_communication,
		development: m.app_cat_development,
		databases: m.app_cat_databases,
		media: m.app_cat_media,
		smarthome: m.app_cat_smarthome,
		web: m.app_cat_web,
		security: m.app_cat_security,
		operations: m.app_cat_operations
	};
	return labels[c]?.() ?? c;
}

/**
 * Icon colours of the templates (the palette of the format, docs/app-vorlagen.md). The
 * classes are spelled out so that Tailwind generates them.
 */
const iconColors: Record<string, string> = {
	blue: 'bg-[#0082C9]',
	green: 'bg-[#609926]',
	royal: 'bg-[#175DDC]',
	forest: 'bg-[#17541F]',
	indigo: 'bg-[#4250AF]',
	cyan: 'bg-[#0E7490]',
	steel: 'bg-[#336791]',
	red: 'bg-[#D82C20]',
	slate: 'bg-[#3C5280]',
	sky: 'bg-[#18BCF2]',
	purple: 'bg-[#7B3FB9]',
	ocean: 'bg-[#21759B]',
	orange: 'bg-[#C2410C]',
	gray: 'bg-[#5B6478]'
};

export function iconClass(color: string): string {
	return iconColors[color] ?? 'bg-[#5B6478]';
}

/** Link to the install form of an app. */
export function installHref(a: { id: string; sourceId: string }): string {
	const q =
		a.sourceId && a.sourceId !== 'official' ? `?source=${encodeURIComponent(a.sourceId)}` : '';
	return `/apps/${encodeURIComponent(a.id)}${q}`;
}

/** "git.kanzlei-weber.de/it/apps" from a repository URL. */
export function shortRepo(url: string | undefined): string {
	if (!url) return '';
	return url
		.replace(/^[a-z+]+:\/\//i, '')
		.replace(/^[^@/]+@/, '')
		.replace(/:/, '/')
		.replace(/\.git$/, '');
}

/** Name of a catalog; the official one in the language of the interface. */
export function sourceName(id: string, name: string): string {
	return id === 'official' ? m.app_src_official() : name;
}
