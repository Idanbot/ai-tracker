import type { ThemePreference } from './types';

function readStoredTheme(): ThemePreference {
	if (typeof window === 'undefined') return 'system';
	try {
		const raw = window.localStorage.getItem('color-scheme');
		if (raw === 'light' || raw === 'dark') return raw;
	} catch {
		// Ignore storage errors.
	}
	return 'system';
}

function applyThemeMeta(pref: ThemePreference) {
	if (typeof document === 'undefined') return;
	const meta = document.querySelector<HTMLMetaElement>('meta[name="color-scheme"]');
	if (meta) {
		meta.content = pref === 'system' ? 'light dark' : pref;
	}
}

export function createThemeState() {
	let preference = $state<ThemePreference>('system');

	function init() {
		preference = readStoredTheme();
		applyThemeMeta(preference);
		const onStorage = (e: StorageEvent) => {
			if (e.key === 'color-scheme') {
				preference = e.newValue === 'light' || e.newValue === 'dark' ? e.newValue : 'system';
				applyThemeMeta(preference);
			}
		};
		window.addEventListener('storage', onStorage);
		return () => window.removeEventListener('storage', onStorage);
	}

	function set(next: ThemePreference) {
		preference = next;
		applyThemeMeta(next);
		try {
			if (next === 'system') {
				window.localStorage.removeItem('color-scheme');
			} else {
				window.localStorage.setItem('color-scheme', next);
			}
		} catch {
			// Ignore storage errors.
		}
	}

	function cycle() {
		const order: ThemePreference[] = ['system', 'dark', 'light'];
		const next = order[(order.indexOf(preference) + 1) % order.length];
		set(next);
	}

	return {
		get value() {
			return preference;
		},
		init,
		set,
		cycle
	};
}

export function runViewTransition(fn: () => void) {
	if (
		typeof document !== 'undefined' &&
		'startViewTransition' in document &&
		!window.matchMedia('(prefers-reduced-motion: reduce)').matches
	) {
		(document as Document & { startViewTransition: (cb: () => void) => void }).startViewTransition(fn);
		return;
	}
	fn();
}
