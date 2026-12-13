package artdir

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"visualizer/internal/listen"
)

// ScriptPatch is the closed-vocabulary JSON patch returned by the optional LLM Art Director.
// Invalid/out-of-vocabulary patches are safely discarded while keeping the deterministic draft.
type ScriptPatch struct {
	ChosenFamilyID string   `json:"chosen_family_id,omitempty"` // must belong to top-k candidates
	HeroArchetype  string   `json:"hero_archetype,omitempty"`   // must belong to chosen family's heroes
	AccentHex      string   `json:"accent_hex,omitempty"`       // optional #RRGGBB override
	Layer1Shell    string   `json:"layer1_shell,omitempty"`     // must belong to chosen family's layer1_shells
	Concept        string   `json:"concept,omitempty"`          // short paragraph for show log
}

// DraftResult bundles the generated ShowScript, top-k scored candidates, and whether LLM patched it.
type DraftResult struct {
	Script     *ShowScript    `json:"script"`
	TopK       []ScoredFamily `json:"top_k"`
	UsedLLM    bool           `json:"used_llm"`
	LLMReason  string         `json:"llm_reason,omitempty"`
}

// ArtDirector composes Show Bibles and Show Scripts offline by default, optionally enhancing
// drafts via Claude Vision when configured.
type ArtDirector struct {
	Library    *StyleLibrary
	Feedback   *FeedbackStore
	HTTPClient *http.Client
	APIKey     string
	Endpoint   string
	Model      string
}

// NewArtDirector builds an ArtDirector configured from env (`ANTHROPIC_API_KEY` optional).
func NewArtDirector(lib *StyleLibrary, feedback *FeedbackStore) *ArtDirector {
	return &ArtDirector{
		Library:  lib,
		Feedback: feedback,
		HTTPClient: &http.Client{
			Timeout: 30 * time.Second,
		},
		APIKey:   strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")),
		Endpoint: "https://api.anthropic.com/v1/messages",
		Model:    "claude-sonnet-4-20250514",
	}
}

// ComposeTrack generates a complete validated ShowScript using the deterministic rule composer first,
// then optionally applies a closed-vocabulary Claude Vision JSON patch when APIKey != "" and allowLLM is true.
func (ad *ArtDirector) ComposeTrack(
	ctx context.Context,
	profile *listen.TrackProfile,
	bible *ShowBible,
	recentHistory []string,
	sameAlbumPrev bool,
	seed uint64,
	allowLLM bool,
) (*DraftResult, error) {
	if ad == nil || ad.Library == nil {
		return nil, fmt.Errorf("ArtDirector missing StyleLibrary")
	}
	if profile == nil {
		return nil, fmt.Errorf("nil TrackProfile")
	}

	var bibleFamilies []string
	var constraints *BibleConstraints
	if bible != nil {
		if bible.IsAlbum {
			bibleFamilies = bible.PrimaryFamilies
		}
		constraints = &BibleConstraints{
			PreferredHero: bible.RecurringHero,
			Motif:         bible.RecurringMotif,
		}
		for _, a := range bible.Assignments {
			if a.TrackKey == profile.TrackKey {
				seed = a.Seed
				if a.AccentHex != "" {
					constraints.LockedAccentHex = a.AccentHex
				}
				break
			}
		}
	}

	scored := ScoreFamilies(ad.Library, profile, profile.Cover, ScoreOptions{
		RecentHistory: recentHistory,
		SameAlbumPrev: sameAlbumPrev,
		BibleFamilies: bibleFamilies,
		Feedback:      ad.Feedback,
	})
	if len(scored) == 0 {
		return nil, fmt.Errorf("no style families available in library")
	}

	topK := scored
	if len(topK) > 4 {
		topK = topK[:4]
	}

	chosen := topK[0].Family
	// If track already has an explicit ShowBible assignment, honor it cleanly.
	if bible != nil {
		for _, a := range bible.Assignments {
			if a.TrackKey == profile.TrackKey {
				if assignedFam, ok := ad.Library.Families[a.FamilyID]; ok {
					chosen = assignedFam
				}
				break
			}
		}
	}

	variants, err := GenerateTrackVariants(chosen, profile, profile.Cover, constraints, seed)
	if err != nil {
		return nil, err
	}
	script, err := BuildShowScript(chosen, profile, variants, profile.Source != listen.SourceKnownAudio)
	if err != nil {
		return nil, err
	}

	res := &DraftResult{
		Script: script,
		TopK:   topK,
	}

	if allowLLM && ad.APIKey != "" {
		patch, perr := ad.queryClaudePatch(ctx, profile, bible, topK, script)
		if perr == nil {
			if patched, applyErr := ad.ApplyValidatedPatch(script, profile, bible, topK, constraints, seed, patch); applyErr == nil {
				res.Script = patched
				res.UsedLLM = true
				res.LLMReason = "validated Claude Vision JSON patch"
			} else {
				res.LLMReason = "discarded invalid patch: " + applyErr.Error()
			}
		} else {
			res.LLMReason = "llm skipped: " + perr.Error()
		}
	}

	return res, nil
}

// ApplyValidatedPatch applies a ScriptPatch strictly within the top-k candidate families and closed
// family vocabularies; any invalid field causes an error so the caller keeps the deterministic draft.
func (ad *ArtDirector) ApplyValidatedPatch(
	draft *ShowScript,
	profile *listen.TrackProfile,
	bible *ShowBible,
	topK []ScoredFamily,
	constraints *BibleConstraints,
	seed uint64,
	patch *ScriptPatch,
) (*ShowScript, error) {
	if patch == nil {
		return nil, fmt.Errorf("nil patch")
	}
	targetFam := ad.Library.Families[draft.FamilyID]
	if patch.ChosenFamilyID != "" {
		inTopK := false
		for _, c := range topK {
			if c.Family.ID == patch.ChosenFamilyID {
				inTopK = true
				targetFam = c.Family
				break
			}
		}
		if !inTopK || targetFam == nil {
			return nil, fmt.Errorf("chosen_family_id %q not in scored top-k", patch.ChosenFamilyID)
		}
	}
	if patch.HeroArchetype != "" && !containsStr(targetFam.Heroes, patch.HeroArchetype) {
		return nil, fmt.Errorf("hero_archetype %q not in %s vocabulary", patch.HeroArchetype, targetFam.ID)
	}
	if patch.Layer1Shell != "" && !containsStr(targetFam.Layer1Shells, patch.Layer1Shell) {
		return nil, fmt.Errorf("layer1_shell %q not in %s vocabulary", patch.Layer1Shell, targetFam.ID)
	}
	if patch.AccentHex != "" && !hexColorRe.MatchString(patch.AccentHex) {
		return nil, fmt.Errorf("invalid accent_hex %q", patch.AccentHex)
	}

	mergedConstraints := BibleConstraints{}
	if constraints != nil {
		mergedConstraints = *constraints
	}
	if patch.HeroArchetype != "" {
		mergedConstraints.PreferredHero = patch.HeroArchetype
	}
	if patch.AccentHex != "" {
		mergedConstraints.LockedAccentHex = patch.AccentHex
	}

	variants, err := GenerateTrackVariants(targetFam, profile, profile.Cover, &mergedConstraints, seed)
	if err != nil {
		return nil, err
	}
	if patch.Layer1Shell != "" {
		for _, v := range variants {
			v.Layer1Shell = patch.Layer1Shell
			v.DNAHash = computeDNAHash(v)
		}
	}

	out, err := BuildShowScript(targetFam, profile, variants, draft.Modular)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(patch.Concept) != "" {
		out.Concept = strings.TrimSpace(patch.Concept)
	}
	return out, nil
}

func (ad *ArtDirector) queryClaudePatch(
	ctx context.Context,
	profile *listen.TrackProfile,
	bible *ShowBible,
	topK []ScoredFamily,
	draft *ShowScript,
) (*ScriptPatch, error) {
	if ad.HTTPClient == nil {
		return nil, fmt.Errorf("nil HTTPClient")
	}
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	var topDesc []map[string]any
	for _, s := range topK {
		topDesc = append(topDesc, map[string]any{
			"id":            s.Family.ID,
			"score":         s.Score,
			"heroes":        s.Family.Heroes,
			"layer1_shells": s.Family.Layer1Shells,
			"default_accent": s.Family.Palette.DefaultAccent,
		})
	}
	promptObj := map[string]any{
		"track": map[string]any{
			"title":   profile.Title,
			"artist":  profile.Artist,
			"bpm":     profile.BPM,
			"mood":    profile.Mood,
			"sections": len(profile.Sections),
		},
		"bible_motif": func() string {
			if bible != nil {
				return bible.RecurringMotif
			}
			return ""
		}(),
		"draft_family": draft.FamilyID,
		"top_k":        topDesc,
		"instruction":  "Return ONLY valid JSON matching {chosen_family_id, hero_archetype, layer1_shell, accent_hex, concept} strictly picking from top_k.",
	}
	promptBytes, _ := json.Marshal(promptObj)

	content := []map[string]any{
		{"type": "text", "text": string(promptBytes)},
	}
	if profile.Cover != nil && profile.Cover.SourcePath != "" && profile.Cover.SourcePath != "embedded" {
		if rawImg, err := os.ReadFile(profile.Cover.SourcePath); err == nil && len(rawImg) <= 4<<20 {
			mt := "image/jpeg"
			if strings.HasSuffix(strings.ToLower(profile.Cover.SourcePath), ".png") {
				mt = "image/png"
			}
			content = append(content, map[string]any{
				"type": "image",
				"source": map[string]string{
					"type":       "base64",
					"media_type": mt,
					"data":       base64.StdEncoding.EncodeToString(rawImg),
				},
			})
		}
	}

	reqBody, _ := json.Marshal(map[string]any{
		"model":      ad.Model,
		"max_tokens": 300,
		"system":     "You are the Colossus Engine Art Director. Respond strictly with one JSON object of validated closed-vocabulary patch fields.",
		"messages": []map[string]any{
			{"role": "user", "content": content},
		},
	})
	req, err := http.NewRequestWithContext(cctx, http.MethodPost, ad.Endpoint, bytes.NewReader(reqBody))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", ad.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")

	resp, err := ad.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("anthropic HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}

	var apiResp struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 512*1024)).Decode(&apiResp); err != nil {
		return nil, err
	}
	if len(apiResp.Content) == 0 {
		return nil, fmt.Errorf("empty LLM content")
	}
	txt := strings.TrimSpace(apiResp.Content[0].Text)
	txt = strings.TrimPrefix(txt, "```json")
	txt = strings.TrimPrefix(txt, "```")
	txt = strings.TrimSuffix(txt, "```")
	txt = strings.TrimSpace(txt)

	var patch ScriptPatch
	if err := json.Unmarshal([]byte(txt), &patch); err != nil {
		return nil, fmt.Errorf("invalid LLM JSON: %w", err)
	}
	return &patch, nil
}
