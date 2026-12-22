<script lang="ts">
	import { goto } from "$app/navigation";
	import { resolve } from "$app/paths";
	import { page } from "$app/state";
	import { Gamepad2, Menu, Search } from "@lucide/svelte";
	import { DropdownMenu } from "bits-ui";
	import { onMount, untrack } from "svelte";
	import type { Snippet } from "svelte";
	import { getProfile, logoutSession } from '#lib/api/client.js';
	import { i18n } from '#lib/i18n/store.svelte.js';
	import { logger } from '#lib/utils/logger.js';
	import { getJobsSummary } from "#lib/api/client.js";
	import { bootstrapSession } from "#lib/session/bootstrap.svelte.js";
	import { uploadQueue } from "#lib/uploads/shared.js";
	import { loginPathFor } from "#lib/share/paths.js";
	import { useTranslate } from "#lib/i18n/helpers.js";
	import { display } from '#lib/display.svelte.js';
	import { account } from '#lib/session/account.svelte.js';
	import { setUserAppearance } from "#lib/appearance.js";
	import { platforms } from "#lib/platforms/catalog.svelte.js";
	import { librarySearchTarget } from "#lib/library/search.js";
	import Select from "#lib/components/ui/Select.svelte";
	import Hint from "#lib/components/ui/Hint.svelte";

	type Props = {
		activePath: string;
		children: Snippet;
	};

	let { activePath, children }: Props = $props();

	/** Counts failed background work for the menu badge. A failure to count shows no badge. */
	function refreshFailedJobs(): void {
		if (!isAdmin) return;
		void getJobsSummary()
			.then((summary) => {
				failedJobs = Object.values(summary.failed).reduce((total, count) => total + count, 0);
			})
			.catch(() => (failedJobs = 0));
	}

	// Counted again on every page change, so retrying from the jobs page clears the badge.
	$effect(() => {
		void activePath;
		untrack(refreshFailedJobs);
	});

	let selectedPlatform = $state("");
	// Administrators get the Users page; learned from the profile once signed in.
	const isAdmin = $derived(account.isAdmin);
	/** Background work that failed, shown on the menu for administrators. */
	let failedJobs = $state(0);
	let searchText = $state("");

	// The platforms the library actually holds. A platform named in the URL but not (or no
	// longer) listed still gets an option, so the selection stays visible.
	const platformOptions = $derived.by(() => {
		const options = platforms.items.map((platform) => ({ value: platform.key, label: platform.name }));
		if (selectedPlatform && !options.some((option) => option.value.toLowerCase() === selectedPlatform.toLowerCase())) {
			options.push({ value: selectedPlatform, label: platforms.nameFor(selectedPlatform) });
		}
		return options;
	});
	/** The URL's platform as its option spells it, which may differ in case. */
	const platformValue = $derived(
		platformOptions.find((option) => option.value.toLowerCase() === selectedPlatform.toLowerCase())?.value ?? selectedPlatform,
	);
	const translate = useTranslate(i18n);
	const navLinks = $derived([
		{ path: "/library" as const, label: translate("nav.library", "Library") },
		{ path: "/shelves" as const, label: translate("nav.shelves", "Shelves") },
		{ path: "/collection" as const, label: translate("nav.collection", "Collection") },
		{ path: "/downloads" as const, label: translate("nav.downloads", "Downloads") },
		{ path: "/uploads" as const, label: translate("nav.uploads", "Uploads") },
	]);
	const uploadsInProgress = $derived(
		translate("nav.uploadsInProgress", "Uploads: {count} in progress", { count: uploadQueue.transferringCount }),
	);
	/** The header's filters lead to the library from any page, keeping focus in the control. */
	async function updateLibrarySearchParams(nextPlatform: string, nextQuery: string): Promise<void> {
		const target = librarySearchTarget(page.url, nextPlatform, nextQuery);
		// reset: false keeps focus in the control and the scroll position.
		await goto(target.href, { replace: target.replace, reset: false });
	}

	function changePlatform(platform: string): void {
		selectedPlatform = platform;
		void updateLibrarySearchParams(selectedPlatform, searchText);
	}

	function changeSearch(event: Event): void {
		searchText = (event.currentTarget as HTMLInputElement).value;
		void updateLibrarySearchParams(selectedPlatform, searchText);
	}

	/** Whether the page belongs to a link's section: a ROM's page belongs to the library. */
	function inSection(path: string): boolean {
		return isActive(path) || (path === "/library" && activePath.startsWith("/rom/"));
	}

	function isActive(path: string): boolean {
		return activePath === path || activePath.startsWith(`${path}/`);
	}

	async function logout(): Promise<void> {
		// Uploads belong to this account: none may carry on, or finish under the next one signed in.
		uploadQueue.cancel();
		try {
			await logoutSession();
		} catch (error) {
			logger.warn("Server logout failed; clearing the local session anyway.", error);
		}
		// The sign-in page shows the application default font and theme, not this user's.
		setUserAppearance(null);
		display.apply(null);
		account.set(null);
		await goto(resolve("/login"), { replace: true });
	}

	// Uploads, scrapes, and deletions change which platforms exist; refresh on every navigation.
	$effect(() => {
		void activePath;
		void platforms.refresh();
	});

	$effect(() => {
		if (activePath === "/library") {
			selectedPlatform = page.url.searchParams.get("platform") ?? "";
			searchText = page.url.searchParams.get("q") ?? "";
			return;
		}

		selectedPlatform = "";
		searchText = "";
	});

	onMount(() => {
		const handleSessionExpired = () => {
			uploadQueue.cancel();
			setUserAppearance(null);
			display.apply(null);
			account.set(null);
			// Someone opening a share link with an expired session comes back to it after signing in.
			void goto(`${resolve("/login")}${loginPathFor(page.url.pathname).slice("/login".length)}`, { replace: true });
		};
		window.addEventListener(
			"retroxide:session-expired",
			handleSessionExpired,
		);
		// Reloading or closing the tab loses the picked files, so the browser asks first.
		const warnBeforeLeaving = (event: BeforeUnloadEvent) => {
			if (uploadQueue.transferring) event.preventDefault();
		};
		window.addEventListener("beforeunload", warnBeforeLeaving);
		const refreshPlatforms = () => void platforms.refresh();
		window.addEventListener("focus", refreshPlatforms);
		// The account's language wins over the browser's, on every device the user signs in on.
		// The profile usually arrived with the bootstrap; it is fetched only when it did not.
		void i18n
			.initialize()
			.then(() => bootstrapSession.takeProfile() ?? getProfile())
			.then((profile) => {
				account.set(profile);
				refreshFailedJobs();
				setUserAppearance(profile);
				display.apply(profile);
				return i18n.applyAccountLocale(profile.locale);
			})
			.catch((error: unknown) =>
				logger.warn("Unable to apply the account language.", error),
			);
		return () => {
			window.removeEventListener("beforeunload", warnBeforeLeaving);
			window.removeEventListener(
				"retroxide:session-expired",
				handleSessionExpired,
			);
			window.removeEventListener("focus", refreshPlatforms);
		};
	});
</script>

<div class="app-shell">
	<a class="skip-link" href="#app-shell-content"
		>{translate("app.shell.skip", "Skip to content")}</a
	>

	<header class="app-shell__header">
		<a
			class="app-shell__brand"
			href={resolve("/library")}
			aria-label={translate("nav.library", "Library")}
		>
			<img
				class="app-shell__brand-image app-shell__brand-image--main"
				src="/components/main-logo.png"
				alt={translate("app.shell.brand", "Retroxide")}
			/>
			<img
				class="app-shell__brand-image app-shell__brand-image--mini"
				src="/components/mini-logo.png"
				alt={translate("app.shell.brand", "Retroxide")}
			/>
		</a>

		<div
			class="app-shell__controls"
			aria-label={translate("app.shell.controls", "Application controls")}
		>
			<label
				class="app-shell__control-group"
			>
				<span class="app-shell__assistive"
					>{translate("rom.fields.platform", "Platform")}</span
				>
				<Select
					value={platformValue}
					onchange={changePlatform}
					onopen={() => void platforms.refresh({ force: true })}
					items={[{ value: "", label: translate("rom.fields.platform", "Platform") }, ...platformOptions]}
					aria-label={translate("rom.fields.platform", "Platform")}
				>
					{#snippet icon()}<Gamepad2 size={15} strokeWidth={2.5} aria-hidden="true" />{/snippet}
				</Select>
			</label>

			<label
				class="app-shell__control-group app-shell__control-group--search"
			>
				<span class="app-shell__assistive"
					>{translate(
						"app.shell.search_label",
						"Search library",
					)}</span
				>
				<span class="app-shell__control-icon" aria-hidden="true"
					><Search size={15} strokeWidth={2.5} /></span
				>
				<input
					type="search"
					value={searchText}
					oninput={changeSearch}
					placeholder={translate(
						"app.shell.search_placeholder",
						"Search",
					)}
					aria-label={translate(
						"app.shell.search_label",
						"Search library",
					)}
				/>
			</label>

		</div>
	</header>

	<nav
		class="app-shell__nav"
		aria-label={translate("app.shell.navigation", "Primary navigation")}
	>
		<!-- The same links on every page; the current one is marked. -->
		{#snippet navLink(link: (typeof navLinks)[number], busy: boolean, props: Record<string, unknown> = {})}
			<a
				{...props}
				href={resolve(link.path)}
				class={["app-shell__link", { current: inSection(link.path) }]}
				aria-current={activePath === link.path ? "page" : undefined}
				aria-label={busy ? uploadsInProgress : undefined}
			>
				{link.label}
				{#if busy}
					<span class="app-shell__nav-count" aria-hidden="true">{uploadQueue.transferringCount}</span>
				{/if}
			</a>
		{/snippet}
		<!-- Phones: the links fold into this menu, top left, opposite the profile icon. -->
		<DropdownMenu.Root>
			<DropdownMenu.Trigger
				class="app-shell__pages"
				aria-label={uploadQueue.transferring ? `${translate("nav.pages", "Pages")}, ${uploadsInProgress}` : translate("nav.pages", "Pages")}
			>
				<Menu size={22} strokeWidth={2.5} aria-hidden="true" />
				{#if uploadQueue.transferring}
					<span class="app-shell__nav-count" aria-hidden="true">{uploadQueue.transferringCount}</span>
				{/if}
			</DropdownMenu.Trigger>
			<DropdownMenu.Portal>
				<DropdownMenu.Content class="app-shell__menu" align="start" sideOffset={6} collisionPadding={8} preventScroll={false}>
					{#each navLinks as link (link.path)}
						{const busy = $derived(link.path === "/uploads" && uploadQueue.transferring)}
						<DropdownMenu.Item>
							{#snippet child({ props })}
								<a
									{...props}
									href={resolve(link.path)}
									aria-current={inSection(link.path) ? "page" : undefined}
									aria-label={busy ? uploadsInProgress : undefined}
								>
									{link.label}
									{#if busy}<span class="app-shell__menu-count app-shell__menu-count--busy" aria-hidden="true">{uploadQueue.transferringCount}</span>{/if}
								</a>
							{/snippet}
						</DropdownMenu.Item>
					{/each}
				</DropdownMenu.Content>
			</DropdownMenu.Portal>
		</DropdownMenu.Root>
		{#each navLinks as link (link.path)}
			{#if link.path === "/uploads" && uploadQueue.transferring}
				<Hint hint={uploadsInProgress}>
					{#snippet child({ props })}{@render navLink(link, true, props)}{/snippet}
				</Hint>
			{:else}
				{@render navLink(link, false)}
			{/if}
		{/each}
		<DropdownMenu.Root>
			<Hint hint={translate("nav.profile", "Profile and settings")}>
				{#snippet child({ props })}
					<DropdownMenu.Trigger
						{...props}
						class={`app-shell__profile${isActive("/profile") || isActive("/users") || isActive("/audit") || isActive("/jobs") ? " current" : ""}`}
						aria-label={translate("nav.profile", "Profile and settings")}
					>
						<img src="/components/btns/user.png" alt="" aria-hidden="true" />
						{#if isAdmin && failedJobs > 0}
							<span class="app-shell__nav-count app-shell__nav-count--alert" aria-hidden="true">{failedJobs}</span>
						{/if}
					</DropdownMenu.Trigger>
				{/snippet}
			</Hint>
			<DropdownMenu.Portal>
				<!-- preventScroll is off: locking the page would remove its scrollbar and shift it sideways. -->
				<DropdownMenu.Content class="app-shell__menu" align="end" sideOffset={6} collisionPadding={8} preventScroll={false}>
					<DropdownMenu.Item>
						{#snippet child({ props })}
							<a {...props} href={resolve("/profile")} aria-current={isActive("/profile") ? "page" : undefined}>
								{translate("nav.profile", "Profile and settings")}
							</a>
						{/snippet}
					</DropdownMenu.Item>
					{#if isAdmin}
						<DropdownMenu.Item>
							{#snippet child({ props })}
								<a {...props} href={resolve("/users")} aria-current={isActive("/users") ? "page" : undefined}>
									{translate("nav.users", "Users")}
								</a>
							{/snippet}
						</DropdownMenu.Item>
						<DropdownMenu.Item>
							{#snippet child({ props })}
								<a {...props} href={resolve("/audit")} aria-current={isActive("/audit") ? "page" : undefined}>
									{translate("nav.audit", "Audit log")}
								</a>
							{/snippet}
						</DropdownMenu.Item>
						<DropdownMenu.Item>
							{#snippet child({ props })}
								<a
									{...props}
									href={resolve("/jobs")}
									aria-current={isActive("/jobs") ? "page" : undefined}
									aria-label={failedJobs > 0 ? translate("nav.jobsFailed", "Jobs, {count} failed", { count: failedJobs }) : undefined}
								>
									{translate("nav.jobs", "Jobs")}
									{#if failedJobs > 0}<span class="app-shell__menu-count" aria-hidden="true">{failedJobs}</span>{/if}
								</a>
							{/snippet}
						</DropdownMenu.Item>
					{/if}
					<DropdownMenu.Item onSelect={() => void logout()} title={translate("common.actions.logoutHint", "Sign out on every device")}>
						{translate("common.actions.logout", "Log out")}
					</DropdownMenu.Item>
				</DropdownMenu.Content>
			</DropdownMenu.Portal>
		</DropdownMenu.Root>
	</nav>

	<main class="app-shell__content" id="app-shell-content" tabindex="-1">
		{@render children()}
	</main>

	{#if account.profile?.server_version}
		<footer class="app-shell__footer">
			{translate("app.shell.brand", "Retroxide")} {account.profile.server_version}
		</footer>
	{/if}
</div>
