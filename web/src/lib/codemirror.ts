/**
 * CodeMirror 6 set-up for the stack and file editors. Loaded on demand (dynamic import), so the
 * editor code is not part of the main bundle.
 *
 * CSP note: CodeMirror injects its styles through `style-mod`. In a normal document that is a
 * <style> element, which the app's policy (`style-src 'self'`) blocks. Inside a shadow root
 * style-mod uses a constructable stylesheet (`adoptedStyleSheets`) instead, and those are not
 * subject to `style-src`. So the editor lives in a shadow root of its host element and the
 * policy needs no exception. CSS custom properties (fonts) and @font-face rules of the page
 * still apply inside the shadow tree.
 */
import { basicSetup } from 'codemirror';
import { indentWithTab } from '@codemirror/commands';
import { json } from '@codemirror/lang-json';
import { yaml } from '@codemirror/lang-yaml';
import { lintGutter, setDiagnostics, type Diagnostic } from '@codemirror/lint';
import { openSearchPanel } from '@codemirror/search';
import { Compartment, EditorSelection, EditorState, type Extension } from '@codemirror/state';
import { EditorView, keymap } from '@codemirror/view';
import { getLocale, m } from '#lib/i18n.ts';

export interface EditorIssue {
	line: number;
	severity: 'error' | 'warning';
	message: string;
}

/** Syntax highlighting of the editor. */
export type EditorLanguage = 'yaml' | 'json' | 'text';

export interface CodeEditorOptions {
	doc: string;
	language: EditorLanguage;
	readOnly: boolean;
	/** Accessible name of the editing area. */
	label: string;
	onChange: (doc: string) => void;
	onSave: () => void;
}

export interface CodeEditorHandle {
	getDoc(): string;
	/** Replaces the content and clears the undo history (e.g. after reloading). */
	setDoc(doc: string): void;
	setIssues(issues: EditorIssue[]): void;
	gotoLine(line: number): void;
	openSearch(): void;
	setReadOnly(readOnly: boolean): void;
	focus(): void;
	destroy(): void;
}

/** German texts for CodeMirror's own UI (search panel, lint gutter, folding). */
function phrases(): Extension {
	if (getLocale() !== 'de') return [];
	return EditorState.phrases.of({
		Find: m.cm_find(),
		Replace: m.cm_replace(),
		next: m.cm_next(),
		previous: m.cm_previous(),
		all: m.cm_all(),
		'match case': m.cm_match_case(),
		regexp: m.cm_regexp(),
		'by word': m.cm_by_word(),
		replace: m.cm_replace_one(),
		'replace all': m.cm_replace_all(),
		close: m.common_close(),
		'current match': m.cm_current_match(),
		'on line': m.cm_on_line(),
		'replaced match on line $': m.cm_replaced_on_line(),
		'replaced $ matches': m.cm_replaced_matches(),
		'Go to line': m.cm_goto_line(),
		go: m.cm_go(),
		Diagnostics: m.cm_diagnostics(),
		'No diagnostics': m.cm_no_diagnostics(),
		'Folded lines': m.cm_folded_lines(),
		'Unfolded lines': m.cm_unfolded_lines(),
		to: m.cm_to(),
		'folded code': m.cm_folded_code(),
		unfold: m.cm_unfold(),
		'Fold line': m.cm_fold_line(),
		'Unfold line': m.cm_unfold_line(),
		'Control character': m.cm_control_character()
	});
}

const theme = EditorView.theme({
	'&': { height: '100%', fontSize: '13px', backgroundColor: '#ffffff' },
	'&.cm-focused': { outline: 'none' },
	'.cm-scroller': { fontFamily: 'var(--font-mono)', lineHeight: '1.6' },
	'.cm-gutters': {
		backgroundColor: '#f8fafc',
		color: '#5b6478',
		borderRight: '1px solid #e4e8f0'
	},
	'.cm-activeLine': { backgroundColor: '#f3f7fe' },
	'.cm-activeLineGutter': { backgroundColor: '#eaf1fc', color: '#101828' },
	'.cm-panels': { backgroundColor: '#f8fafc', color: '#101828' },
	'.cm-panels.cm-panels-top': { borderBottom: '1px solid #e4e8f0' },
	'.cm-panels.cm-panels-bottom': { borderTop: '1px solid #e4e8f0' },
	'.cm-panel.cm-search': {
		fontFamily: 'var(--font-sans)',
		fontSize: '13px',
		padding: '6px 28px 6px 8px'
	},
	'.cm-panel.cm-search label': { fontSize: '13px' },
	'.cm-panel.cm-search [name=close]': { fontSize: '18px', right: '8px' },
	'.cm-textfield': {
		fontSize: '13px',
		border: '1px solid #c9d4e8',
		borderRadius: '6px',
		padding: '3px 8px',
		backgroundColor: '#ffffff'
	},
	'.cm-button': {
		fontSize: '13px',
		padding: '3px 10px',
		backgroundImage: 'none',
		backgroundColor: '#ffffff',
		border: '1px solid #c9d4e8',
		borderRadius: '6px',
		color: '#1f4b99',
		fontWeight: '600'
	},
	'.cm-tooltip': { fontFamily: 'var(--font-sans)', fontSize: '13px' },
	'.cm-selectionMatch': { backgroundColor: '#dbeafe' }
});

export function createCodeEditor(parent: HTMLElement, o: CodeEditorOptions): CodeEditorHandle {
	const readOnly = new Compartment();
	let isReadOnly = o.readOnly;
	const extensions = (): Extension[] => [
		basicSetup,
		// Tab indents; Escape followed by Tab leaves the editor (CodeMirror's focus escape).
		keymap.of([
			{
				key: 'Mod-s',
				preventDefault: true,
				run: () => {
					o.onSave();
					return true;
				}
			},
			indentWithTab
		]),
		o.language === 'yaml' ? yaml() : o.language === 'json' ? json() : [],
		lintGutter(),
		phrases(),
		theme,
		readOnly.of(EditorState.readOnly.of(isReadOnly)),
		EditorView.contentAttributes.of({ 'aria-label': o.label }),
		EditorView.updateListener.of((u) => {
			if (u.docChanged) o.onChange(u.state.doc.toString());
		})
	];

	const root = parent.shadowRoot ?? parent.attachShadow({ mode: 'open' });
	root.replaceChildren();
	const view = new EditorView({
		parent: root,
		root,
		state: EditorState.create({ doc: o.doc, extensions: extensions() })
	});

	return {
		getDoc: () => view.state.doc.toString(),
		setDoc(doc) {
			view.setState(EditorState.create({ doc, extensions: extensions() }));
		},
		setIssues(issues) {
			const doc = view.state.doc;
			const diagnostics: Diagnostic[] = issues
				.filter((i) => i.line >= 1)
				.map((i) => {
					const line = doc.line(Math.min(i.line, doc.lines));
					return { from: line.from, to: line.to, severity: i.severity, message: i.message };
				});
			view.dispatch(setDiagnostics(view.state, diagnostics));
		},
		gotoLine(n) {
			const doc = view.state.doc;
			const line = doc.line(Math.max(1, Math.min(n, doc.lines)));
			view.dispatch({
				selection: EditorSelection.cursor(line.from),
				effects: EditorView.scrollIntoView(line.from, { y: 'center' })
			});
			view.focus();
		},
		openSearch() {
			openSearchPanel(view);
		},
		setReadOnly(value) {
			isReadOnly = value;
			view.dispatch({ effects: readOnly.reconfigure(EditorState.readOnly.of(value)) });
		},
		focus: () => view.focus(),
		destroy: () => view.destroy()
	};
}
