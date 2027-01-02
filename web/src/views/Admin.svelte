<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
  import { api } from "../lib/api";
  import { requests } from "../lib/requests.svelte";
  import type { AdminSection } from "../lib/router.svelte";
  import type { IconName } from "../components/ui/Icon.svelte";
  import SectionShell from "../components/ui/SectionShell.svelte";
  import AdminLibrary from "../components/admin/AdminLibrary.svelte";
  import CoverCheckSection from "../components/admin/CoverCheckSection.svelte";
  import ImportHistorySection from "../components/admin/ImportHistorySection.svelte";
  import CleanupSection from "../components/admin/CleanupSection.svelte";
  import LeftoversSection from "../components/admin/LeftoversSection.svelte";
  import AdminRequests from "../components/admin/AdminRequests.svelte";
  import DownloadsSettings from "../components/admin/DownloadsSettings.svelte";
  import AdminPeople from "../components/admin/AdminPeople.svelte";
  import MusicAssistantCard from "../components/admin/MusicAssistantCard.svelte";

  let { section }: { section: AdminSection } = $props();

  // Leftovers need a downloads folder, not Prowlarr. Without downloads set up the
  // entry waits until the folder is known, so it doesn't vanish under the cursor.
  let hasFolder = $state<boolean | null>(null);
  let asked = false;
  $effect(() => {
    if (requests.configured !== false || asked) return;
    asked = true;
    api
      .leftovers()
      .then((s) => (hasFolder = s.state !== "no_downloads_dir" && s.state !== "downloads_not_found"))
      .catch(() => (hasFolder = true));
  });
  /** Whether a section has something to offer; the open one is listed anyway. */
  const offered = (id: AdminSection) => (id === "requests" ? requests.usable : id === "leftovers" ? requests.usable || hasFolder === true : true);

  const all = $derived<{ id: AdminSection; label: string; icon: IconName }[]>([
    { id: "library", label: m.library_section(), icon: "disc" },
    { id: "covers", label: m.covercheck_section(), icon: "imagecheck" },
    { id: "imports", label: m.ih_section(), icon: "history" },
    { id: "cleanup", label: m.cl_section(), icon: "broom" },
    { id: "leftovers", label: m.lo_section(), icon: "inbox" },
    { id: "requests", label: m.requests_section(), icon: "inbox" },
    { id: "downloads", label: m.downloads_section(), icon: "download" },
    { id: "devices", label: m.ma_devices_section(), icon: "speaker" },
    { id: "people", label: m.users_section(), icon: "people" },
  ]);
  const sections = $derived(all.filter((s) => s.id === section || offered(s.id)));
</script>

<SectionShell title={m.admin_title()} base="/admin" {sections} active={section}>
  {#if section === "library"}
    <AdminLibrary />
  {:else if section === "covers"}
    <CoverCheckSection />
  {:else if section === "imports"}
    <ImportHistorySection />
  {:else if section === "cleanup"}
    <CleanupSection />
  {:else if section === "leftovers"}
    <LeftoversSection />
  {:else if section === "requests"}
    <AdminRequests />
  {:else if section === "downloads"}
    <DownloadsSettings />
  {:else if section === "devices"}
    <MusicAssistantCard />
  {:else if section === "people"}
    <AdminPeople />
  {/if}
</SectionShell>
