<script lang="ts">
  import { m } from "../lib/paraglide/messages.js";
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
  import AdminCast from "../components/admin/AdminCast.svelte";

  let { section }: { section: AdminSection } = $props();

  const sections = $derived<{ id: AdminSection; label: string; icon: IconName }[]>([
    { id: "library", label: m.library_section(), icon: "disc" },
    { id: "covers", label: m.covercheck_section(), icon: "imagecheck" },
    { id: "imports", label: m.ih_section(), icon: "history" },
    { id: "cleanup", label: m.cl_section(), icon: "broom" },
    { id: "leftovers", label: m.lo_section(), icon: "inbox" },
    { id: "requests", label: m.requests_section(), icon: "inbox" },
    { id: "downloads", label: m.downloads_section(), icon: "download" },
    { id: "chromecast", label: m.cast_section(), icon: "cast" },
    { id: "people", label: m.users_section(), icon: "people" },
  ]);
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
  {:else if section === "chromecast"}
    <AdminCast />
  {:else if section === "people"}
    <AdminPeople />
  {/if}
</SectionShell>
