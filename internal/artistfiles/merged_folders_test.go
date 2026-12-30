package artistfiles

import "testing"

// An artist with folders under two names takes the one of its own name, and
// the other one only when there is nothing else.
func TestFoldersOfMergedNames(t *testing.T) {
	x := newFolderIndex()
	for id := int64(1); id <= 2; id++ {
		x.addArtist(id, []string{[]string{"Electric Callboy", "Ye"}[id-1]})
		x.addOtherNames(id, []string{[]string{"Eskimo Callboy", "Kanye West"}[id-1]})
	}
	x.addTrack(1, 1, "Eskimo Callboy/Bury Me/1.mp3")
	x.addTrack(1, 1, "Eskimo Callboy/Bury Me/2.mp3")
	x.addTrack(1, 2, "Electric Callboy/Tekkno/1.mp3")
	x.addTrack(2, 3, "Kanye West/Late Registration/1.mp3")
	got := x.folders()
	if got[1] != "Electric Callboy" || got[2] != "Kanye West" {
		t.Errorf("folders = %v", got)
	}
}
