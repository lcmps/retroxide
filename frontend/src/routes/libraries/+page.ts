import { redirect } from '@sveltejs/kit';

// Shelves were called libraries; links and bookmarks to the old page lead to the new one.
export function load(): never {
	redirect(308, '/shelves');
}
