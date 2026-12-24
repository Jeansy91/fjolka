<script lang="ts">
  // The import dialog for a playlist found by the search, with what follows an import.
  import { m } from "../../lib/paraglide/messages.js";
  import { router } from "../../lib/router.svelte";
  import { toast } from "../../lib/toast.svelte";
  import PlaylistImportDialog from "./PlaylistImportDialog.svelte";

  let { url, onclose }: { url: string; onclose: () => void } = $props();

  function imported(id: number, name: string) {
    onclose();
    toast.show(m.pimport_started({ name }));
    router.go(`/playlists/${id}`);
  }

  function importedMany(count: number) {
    onclose();
    toast.show(m.lib_imported({ count: String(count) }));
  }
</script>

<PlaylistImportDialog initialUrl={url} {onclose} ondone={imported} ondoneMany={importedMany} />
