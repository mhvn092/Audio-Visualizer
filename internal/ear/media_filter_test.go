package ear

import "testing"

func TestIsLikelyVideoMediaFiltersMovies(t *testing.T) {
	if !IsLikelyVideoMedia("Gangs_of_New_York_2002_720p_BrRip_MkvCage_30NAMA.mkv", "", "", "vlc.exe") {
		t.Fatalf("expected MKV BrRip movie to be filtered out")
	}
	if !IsLikelyVideoMedia("Inception", "", "", "MPC-HC.exe") {
		t.Fatalf("expected MPC-HC video player to be filtered out")
	}
	if IsLikelyVideoMedia("Genesys", "Anyma", "Genesys", "Spotify.exe") {
		t.Fatalf("expected Spotify music track to pass")
	}
	if IsLikelyVideoMedia("Agaetis Byrjun", "Sigur Ros", "Agaetis Byrjun", "") {
		t.Fatalf("expected clean music metadata to pass")
	}
}
