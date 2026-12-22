import { fireEvent, screen } from '@testing-library/svelte';

/** Opens a bits-ui Select or Combobox from its trigger or input and picks the named option. */
export async function choose(control: HTMLElement, option: string | RegExp): Promise<void> {
	control.focus();
	await fireEvent.keyDown(control, { key: 'ArrowDown' });
	const item = await screen.findByRole('option', { name: option });
	await fireEvent.pointerUp(item, { pointerType: 'mouse', button: 0 });
	await fireEvent.click(item);
}

/** The option a bits-ui Select shows as picked. */
export function shown(control: HTMLElement): string {
	return control.textContent?.trim() ?? '';
}

/** Whether a bits-ui Checkbox is ticked. */
export function ticked(checkbox: HTMLElement): boolean {
	return checkbox.getAttribute('aria-checked') === 'true';
}
