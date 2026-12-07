package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// SessionStoreVersion is the on-disk JSON schema version for individual stored sessions.
	SessionStoreVersion = 1
	// SessionIndexVersion is the on-disk JSON schema version for per-space multi-session indices.
	SessionIndexVersion = 2
	// MaxStoredTurns caps how many recent turns are kept per session on disk.
	MaxStoredTurns = 50
	// MaxStoredSessions caps how many sessions are kept per space on disk.
	// Pinned sessions are prioritized and protected from eviction by unpinned sessions.
	MaxStoredSessions = 100

	maxStoredStepResultBytes  = 8_000
	maxStoredToolMessageBytes = 16_000
	maxStoredTextBytes        = 64_000
	maxStoredChatReplayBytes  = 256 << 10
	maxSessionTitleRunes      = 40
	maxSessionPreviewRunes    = 80
)

// StoredNarrative is the JSON-persisted form of pre-tool narrative text archived on StepDone.
type StoredNarrative struct {
	Text      string `json:"text"`
	StepIndex int    `json:"stepIndex"`
}

// StoredStep is the JSON-persisted form of a single tool call step.
type StoredStep struct {
	Call   ToolCall `json:"call"`
	Done   bool     `json:"done"`
	Failed bool     `json:"failed,omitempty"`
	Result string   `json:"result,omitempty"`
}

// StoredActionCard is the JSON-persisted form of an action result card.
type StoredActionCard struct {
	ID         string `json:"id,omitempty"`
	Tool       string `json:"tool"`
	Action     string `json:"action"`
	Op         string `json:"op,omitempty"`
	Title      string `json:"title,omitempty"`
	Path       string `json:"path,omitempty"`
	OutPath    string `json:"outPath,omitempty"`
	Detail     string `json:"detail,omitempty"`
	SpaceID    string `json:"spaceID,omitempty"`
	Undoable   bool   `json:"undoable,omitempty"`
	Undone     bool   `json:"undone,omitempty"`
	CreatedNew bool   `json:"createdNew,omitempty"`
	HasBefore  bool   `json:"hasBefore,omitempty"`
}

// StoredTurn is one persisted user turn (question, narratives, tool steps, action cards, and answer).
type StoredTurn struct {
	Question   string             `json:"question"`
	Start      int                `json:"start"`
	Narratives []StoredNarrative  `json:"narratives,omitempty"`
	Steps      []StoredStep       `json:"steps,omitempty"`
	Actions    []StoredActionCard `json:"actions,omitempty"`
	Answer     string             `json:"answer,omitempty"`
	Stopped    bool               `json:"stopped,omitempty"`
	Error      string             `json:"error,omitempty"`
}

// StoredSession holds one persisted assistant conversation.
type StoredSession struct {
	Version   int          `json:"version"`
	SessionID string       `json:"sessionID,omitempty"`
	SpaceID   string       `json:"spaceID"`
	Title     string       `json:"title,omitempty"`
	Mode      Mode         `json:"mode,omitempty"`
	CreatedAt time.Time    `json:"createdAt,omitempty"`
	UpdatedAt time.Time    `json:"updatedAt,omitempty"`
	History   []Message    `json:"history,omitempty"`
	Turns     []StoredTurn `json:"turns,omitempty"`
}

// SessionSummary is the lightweight metadata entry stored in per-space index.json.
type SessionSummary struct {
	SessionID string    `json:"sessionID"`
	SpaceID   string    `json:"spaceID"`
	Title     string    `json:"title"`
	Mode      Mode      `json:"mode,omitempty"`
	TurnCount int       `json:"turnCount"`
	Preview   string    `json:"preview,omitempty"`
	Pinned    bool      `json:"pinned,omitempty"`
	CreatedAt time.Time `json:"createdAt,omitempty"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
}

// SpaceSessionIndex holds a space's active session pointer and ordered summaries.
type SpaceSessionIndex struct {
	Version         int              `json:"version"`
	SpaceID         string           `json:"spaceID"`
	ActiveSessionID string           `json:"activeSessionID,omitempty"`
	Sessions        []SessionSummary `json:"sessions,omitempty"`
}

// SessionStore persists per-space assistant conversations as atomic JSON files
// inside Dir. When Dir is empty, all operations are safe no-ops.
type SessionStore struct {
	Dir string
}

// Load reads the active persisted session for spaceID. It is kept for backward
// compatibility and delegates to LoadActive.
func (s SessionStore) Load(spaceID string) (*StoredSession, error) {
	return s.LoadActive(spaceID)
}

// Save atomically persists sess as the active session for its space. Kept for
// backward compatibility; delegates to SaveSession(sess, true).
func (s SessionStore) Save(sess *StoredSession) error {
	return s.SaveSession(sess, true)
}

// Clear deletes all persisted sessions (v2 directory and any legacy v1 file) for spaceID.
func (s SessionStore) Clear(spaceID string) error {
	if strings.TrimSpace(s.Dir) == "" || strings.TrimSpace(spaceID) == "" {
		return nil
	}
	var firstErr error
	if err := os.RemoveAll(s.spaceDir(spaceID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		firstErr = err
	}
	if err := os.Remove(s.filePath(spaceID)); err != nil && !errors.Is(err, os.ErrNotExist) && firstErr == nil {
		firstErr = err
	}
	return firstErr
}

// List returns all session summaries for spaceID, ordered by UpdatedAt descending.
// If only a legacy v1 single-session file exists, it is read transparently without
// mutating disk.
func (s SessionStore) List(spaceID string) ([]SessionSummary, error) {
	if strings.TrimSpace(s.Dir) == "" || strings.TrimSpace(spaceID) == "" {
		return nil, nil
	}
	idx, _, _, err := s.loadIndex(spaceID)
	if err != nil {
		return nil, err
	}
	if idx == nil || len(idx.Sessions) == 0 {
		return nil, nil
	}
	out := make([]SessionSummary, len(idx.Sessions))
	copy(out, idx.Sessions)
	sortSessionSummaries(out)
	return out, nil
}

// ActiveSessionID returns the currently active session ID for spaceID, or "" if
// the space is on a fresh empty conversation or has no stored sessions.
func (s SessionStore) ActiveSessionID(spaceID string) (string, error) {
	if strings.TrimSpace(s.Dir) == "" || strings.TrimSpace(spaceID) == "" {
		return "", nil
	}
	idx, _, _, err := s.loadIndex(spaceID)
	if err != nil || idx == nil {
		return "", err
	}
	return idx.ActiveSessionID, nil
}

// LoadActive reads the active session for spaceID, returning (nil, nil) if none
// is active or no saved session exists yet.
func (s SessionStore) LoadActive(spaceID string) (*StoredSession, error) {
	if strings.TrimSpace(s.Dir) == "" || strings.TrimSpace(spaceID) == "" {
		return nil, nil
	}
	idx, legacy, fromLegacy, err := s.loadIndex(spaceID)
	if err != nil || idx == nil {
		return nil, err
	}
	if fromLegacy && legacy != nil {
		return legacy, nil
	}
	if strings.TrimSpace(idx.ActiveSessionID) == "" {
		return nil, nil
	}
	sess, err := s.LoadSession(spaceID, idx.ActiveSessionID)
	if err != nil {
		return nil, err
	}
	return sess, nil
}

// LoadSession reads a specific session by spaceID and sessionID. It returns
// (nil, nil) if Dir/spaceID/sessionID is blank or the session does not exist.
func (s SessionStore) LoadSession(spaceID, sessionID string) (*StoredSession, error) {
	if strings.TrimSpace(s.Dir) == "" || strings.TrimSpace(spaceID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	data, err := os.ReadFile(s.sessionFilePath(spaceID, sessionID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			// Fall back to legacy v1 file if not yet migrated.
			legacy, lErr := s.readLegacySession(spaceID)
			if lErr == nil && legacy != nil && legacy.SessionID == sessionID {
				return legacy, nil
			}
			return nil, nil
		}
		return nil, err
	}
	return decodeStoredSession(data, spaceID)
}

// SaveSession atomically persists sess to its per-session file and updates the
// space's index.json (migrating any legacy v1 file automatically). When setActive
// is true, ActiveSessionID in index.json is updated to sess.SessionID; otherwise
// the existing ActiveSessionID is preserved. Input sess is never mutated.
func (s SessionStore) SaveSession(sess *StoredSession, setActive bool) error {
	if strings.TrimSpace(s.Dir) == "" {
		return nil
	}
	if sess == nil || strings.TrimSpace(sess.SpaceID) == "" {
		return errors.New("agent: session spaceID is required")
	}
	clean := sanitizeStoredSession(sess)
	if strings.TrimSpace(clean.SessionID) == "" {
		clean.SessionID = NewSessionID()
	}

	idx, legacy, fromLegacy, err := s.loadIndex(clean.SpaceID)
	if err != nil {
		return err
	}
	if idx == nil {
		idx = &SpaceSessionIndex{
			Version: SessionIndexVersion,
			SpaceID: clean.SpaceID,
		}
	}

	// Migrate legacy v1 session first if it is a different session than the one being saved.
	if fromLegacy && legacy != nil && legacy.SessionID != clean.SessionID {
		if err := s.writeSessionFile(clean.SpaceID, *legacy); err != nil {
			return err
		}
	}

	// Preserve existing Pinned flag and earliest CreatedAt when updating an existing session.
	pinned := false
	for _, existing := range idx.Sessions {
		if existing.SessionID == clean.SessionID {
			pinned = existing.Pinned
			if !existing.CreatedAt.IsZero() && (clean.CreatedAt.IsZero() || existing.CreatedAt.Before(clean.CreatedAt)) {
				clean.CreatedAt = existing.CreatedAt
			}
			break
		}
	}
	if clean.CreatedAt.IsZero() {
		clean.CreatedAt = clean.UpdatedAt
	}
	if strings.TrimSpace(clean.Title) == "" {
		clean.Title = DeriveSessionTitle(&clean)
	}

	if err := s.writeSessionFile(clean.SpaceID, clean); err != nil {
		return err
	}

	sum := summarizeSession(&clean, pinned)
	replaced := false
	for i := range idx.Sessions {
		if idx.Sessions[i].SessionID == sum.SessionID {
			idx.Sessions[i] = sum
			replaced = true
			break
		}
	}
	if !replaced {
		idx.Sessions = append(idx.Sessions, sum)
	}
	if setActive {
		idx.ActiveSessionID = clean.SessionID
	}
	idx.Version = SessionIndexVersion
	idx.SpaceID = clean.SpaceID

	evicted := capSpaceSessions(idx, clean.SessionID)
	if err := s.writeIndex(clean.SpaceID, idx); err != nil {
		return err
	}
	for _, id := range evicted {
		_ = os.Remove(s.sessionFilePath(clean.SpaceID, id))
	}
	if fromLegacy {
		_ = os.Remove(s.filePath(clean.SpaceID))
	}
	return nil
}

// SetActive sets the active session ID for spaceID ("" means fresh empty chat).
// Any legacy v1 session is migrated first so setting "" does not resurrect it on reload.
func (s SessionStore) SetActive(spaceID, sessionID string) error {
	if strings.TrimSpace(s.Dir) == "" || strings.TrimSpace(spaceID) == "" {
		return nil
	}
	idx, legacy, fromLegacy, err := s.loadIndex(spaceID)
	if err != nil {
		return err
	}
	if idx == nil {
		if sessionID == "" {
			return nil
		}
		return os.ErrNotExist
	}
	if fromLegacy && legacy != nil {
		if err := s.writeSessionFile(spaceID, *legacy); err != nil {
			return err
		}
	}
	sessionID = strings.TrimSpace(sessionID)
	if sessionID != "" {
		found := false
		for _, item := range idx.Sessions {
			if item.SessionID == sessionID {
				found = true
				break
			}
		}
		if !found {
			return os.ErrNotExist
		}
	}
	idx.Version = SessionIndexVersion
	idx.SpaceID = spaceID
	idx.ActiveSessionID = sessionID
	if err := s.writeIndex(spaceID, idx); err != nil {
		return err
	}
	if fromLegacy {
		_ = os.Remove(s.filePath(spaceID))
	}
	return nil
}

// TogglePin flips the pinned state of sessionID in spaceID and returns the new
// pinned value. It does not change ActiveSessionID.
func (s SessionStore) TogglePin(spaceID, sessionID string) (bool, error) {
	if strings.TrimSpace(s.Dir) == "" || strings.TrimSpace(spaceID) == "" || strings.TrimSpace(sessionID) == "" {
		return false, nil
	}
	idx, legacy, fromLegacy, err := s.loadIndex(spaceID)
	if err != nil {
		return false, err
	}
	if idx == nil {
		return false, os.ErrNotExist
	}
	if fromLegacy && legacy != nil {
		if err := s.writeSessionFile(spaceID, *legacy); err != nil {
			return false, err
		}
	}
	found := false
	pinned := false
	for i := range idx.Sessions {
		if idx.Sessions[i].SessionID == sessionID {
			idx.Sessions[i].Pinned = !idx.Sessions[i].Pinned
			pinned = idx.Sessions[i].Pinned
			found = true
			break
		}
	}
	if !found {
		return false, os.ErrNotExist
	}
	idx.Version = SessionIndexVersion
	idx.SpaceID = spaceID
	if err := s.writeIndex(spaceID, idx); err != nil {
		return false, err
	}
	if fromLegacy {
		_ = os.Remove(s.filePath(spaceID))
	}
	return pinned, nil
}

// DeleteSession removes sessionID from spaceID's index and deletes its session
// file. If sessionID was active, ActiveSessionID is cleared. Idempotent when missing.
func (s SessionStore) DeleteSession(spaceID, sessionID string) error {
	if strings.TrimSpace(s.Dir) == "" || strings.TrimSpace(spaceID) == "" || strings.TrimSpace(sessionID) == "" {
		return nil
	}
	idx, legacy, fromLegacy, err := s.loadIndex(spaceID)
	if err != nil {
		return err
	}
	if idx == nil {
		return nil
	}
	if fromLegacy && legacy != nil && legacy.SessionID != sessionID {
		if err := s.writeSessionFile(spaceID, *legacy); err != nil {
			return err
		}
	}
	kept := make([]SessionSummary, 0, len(idx.Sessions))
	for _, item := range idx.Sessions {
		if item.SessionID != sessionID {
			kept = append(kept, item)
		}
	}
	idx.Sessions = kept
	if idx.ActiveSessionID == sessionID {
		idx.ActiveSessionID = ""
	}
	idx.Version = SessionIndexVersion
	idx.SpaceID = spaceID
	if err := s.writeIndex(spaceID, idx); err != nil {
		return err
	}
	if err := os.Remove(s.sessionFilePath(spaceID, sessionID)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if fromLegacy {
		_ = os.Remove(s.filePath(spaceID))
	}
	return nil
}

// DeriveSessionTitle extracts a clean, single-line title from sess (preferring
// an explicit sess.Title, otherwise the first non-empty turn question), capped
// to maxSessionTitleRunes.
func DeriveSessionTitle(sess *StoredSession) string {
	if sess == nil {
		return ""
	}
	if title := CleanSummaryText(sess.Title, maxSessionTitleRunes); title != "" {
		return title
	}
	for _, t := range sess.Turns {
		if title := CleanSummaryText(t.Question, maxSessionTitleRunes); title != "" {
			return title
		}
	}
	return ""
}

// CleanSummaryText strips common inline Markdown, collapses whitespace into
// single spaces, and truncates to maxRunes (appending "…" if truncated).
func CleanSummaryText(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	// Replace markdown links [label](url) with label.
	s = mdLinkRe.ReplaceAllString(s, "$1")
	// Strip leading heading / quote / list markers on the first line.
	s = strings.TrimLeft(s, "#> \t")
	for _, pfx := range []string{"- [ ] ", "- [x] ", "- [X] ", "- ", "* ", "+ "} {
		if strings.HasPrefix(s, pfx) {
			s = strings.TrimSpace(s[len(pfx):])
			break
		}
	}
	s = strings.NewReplacer("**", "", "__", "", "~~", "", "`", "", "*", "").Replace(s)
	s = strings.Join(strings.Fields(s), " ")
	if s == "" || maxRunes <= 0 {
		return s
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	rs := []rune(s)
	return strings.TrimSpace(string(rs[:maxRunes])) + "…"
}

var mdLinkRe = regexp.MustCompile(`\[([^\]]+)\]\([^)\n]+\)`)

func deriveSessionPreview(sess *StoredSession) string {
	if sess == nil || len(sess.Turns) == 0 {
		return ""
	}
	for i := len(sess.Turns) - 1; i >= 0; i-- {
		t := sess.Turns[i]
		if p := CleanSummaryText(firstNonFenceLine(t.Answer), maxSessionPreviewRunes); p != "" {
			return p
		}
		if p := CleanSummaryText(t.Question, maxSessionPreviewRunes); p != "" {
			return p
		}
	}
	return ""
}

func firstNonFenceLine(text string) string {
	inFence := false
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		tr := strings.TrimSpace(line)
		if strings.HasPrefix(tr, "```") || strings.HasPrefix(tr, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || tr == "" {
			continue
		}
		return tr
	}
	return ""
}

func summarizeSession(sess *StoredSession, pinned bool) SessionSummary {
	created := sess.CreatedAt
	if created.IsZero() {
		created = sess.UpdatedAt
	}
	return SessionSummary{
		SessionID: sess.SessionID,
		SpaceID:   sess.SpaceID,
		Title:     DeriveSessionTitle(sess),
		Mode:      sess.Mode,
		TurnCount: len(sess.Turns),
		Preview:   deriveSessionPreview(sess),
		Pinned:    pinned,
		CreatedAt: created,
		UpdatedAt: sess.UpdatedAt,
	}
}

func sortSessionSummaries(list []SessionSummary) {
	slices.SortStableFunc(list, func(a, b SessionSummary) int {
		if a.UpdatedAt.After(b.UpdatedAt) {
			return -1
		}
		if a.UpdatedAt.Before(b.UpdatedAt) {
			return 1
		}
		if a.CreatedAt.After(b.CreatedAt) {
			return -1
		}
		if a.CreatedAt.Before(b.CreatedAt) {
			return 1
		}
		return strings.Compare(a.SessionID, b.SessionID)
	})
}

// capSpaceSessions enforces MaxStoredSessions on idx, keeping pinned sessions
// prioritized over unpinned ones, and returns the evicted session IDs.
func capSpaceSessions(idx *SpaceSessionIndex, keepID string) []string {
	sortSessionSummaries(idx.Sessions)
	if len(idx.Sessions) <= MaxStoredSessions {
		return nil
	}
	var pinned, unpinned []SessionSummary
	for _, s := range idx.Sessions {
		if s.Pinned {
			pinned = append(pinned, s)
		} else {
			unpinned = append(unpinned, s)
		}
	}
	var evicted []string
	// Keep up to MaxStoredSessions, filling with pinned first then newest unpinned.
	keep := make([]SessionSummary, 0, MaxStoredSessions)
	if len(pinned) > MaxStoredSessions {
		for _, drop := range pinned[MaxStoredSessions:] {
			evicted = append(evicted, drop.SessionID)
		}
		keep = append(keep, pinned[:MaxStoredSessions]...)
		for _, drop := range unpinned {
			evicted = append(evicted, drop.SessionID)
		}
	} else {
		keep = append(keep, pinned...)
		rem := MaxStoredSessions - len(keep)
		if len(unpinned) > rem {
			// Ensure keepID (just-saved session) is not accidentally dropped.
			chosen := make([]SessionSummary, 0, rem)
			for _, u := range unpinned {
				if len(chosen) < rem {
					chosen = append(chosen, u)
				} else if u.SessionID == keepID && rem > 0 {
					evicted = append(evicted, chosen[len(chosen)-1].SessionID)
					chosen[len(chosen)-1] = u
				} else {
					evicted = append(evicted, u.SessionID)
				}
			}
			keep = append(keep, chosen...)
		} else {
			keep = append(keep, unpinned...)
		}
	}
	sortSessionSummaries(keep)
	idx.Sessions = keep
	if idx.ActiveSessionID != "" {
		stillThere := false
		for _, s := range idx.Sessions {
			if s.SessionID == idx.ActiveSessionID {
				stillThere = true
				break
			}
		}
		if !stillThere {
			idx.ActiveSessionID = ""
		}
	}
	return evicted
}

func (s SessionStore) loadIndex(spaceID string) (*SpaceSessionIndex, *StoredSession, bool, error) {
	data, err := os.ReadFile(s.indexPath(spaceID))
	if err == nil {
		var idx SpaceSessionIndex
		if uErr := json.Unmarshal(data, &idx); uErr != nil {
			return nil, nil, false, uErr
		}
		if idx.SpaceID == "" {
			idx.SpaceID = spaceID
		}
		if idx.Version <= 0 {
			idx.Version = SessionIndexVersion
		}
		for i := range idx.Sessions {
			if idx.Sessions[i].SpaceID == "" {
				idx.Sessions[i].SpaceID = spaceID
			}
			if idx.Sessions[i].Mode != "" {
				idx.Sessions[i].Mode = NormalizeMode(idx.Sessions[i].Mode)
			}
		}
		sortSessionSummaries(idx.Sessions)
		return &idx, nil, false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, false, err
	}
	// Fall back to legacy v1 single-session file (<space>.json).
	legacy, lErr := s.readLegacySession(spaceID)
	if lErr != nil || legacy == nil {
		return nil, nil, false, lErr
	}
	idx := &SpaceSessionIndex{
		Version:         SessionIndexVersion,
		SpaceID:         spaceID,
		ActiveSessionID: legacy.SessionID,
		Sessions:        []SessionSummary{summarizeSession(legacy, false)},
	}
	return idx, legacy, true, nil
}

func (s SessionStore) readLegacySession(spaceID string) (*StoredSession, error) {
	data, err := os.ReadFile(s.filePath(spaceID))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	sess, err := decodeStoredSession(data, spaceID)
	if err != nil || sess == nil {
		return nil, err
	}
	if strings.TrimSpace(sess.SessionID) == "" {
		sum := sha256.Sum256([]byte("legacy:" + spaceID))
		sess.SessionID = "ses_legacy_" + hex.EncodeToString(sum[:6])
	}
	if sess.CreatedAt.IsZero() {
		sess.CreatedAt = sess.UpdatedAt
	}
	if strings.TrimSpace(sess.Title) == "" {
		sess.Title = DeriveSessionTitle(sess)
	}
	return sess, nil
}

func decodeStoredSession(data []byte, spaceID string) (*StoredSession, error) {
	var sess StoredSession
	if err := json.Unmarshal(data, &sess); err != nil {
		return nil, err
	}
	if sess.SpaceID == "" {
		sess.SpaceID = spaceID
	}
	if sess.Mode != "" {
		sess.Mode = NormalizeMode(sess.Mode)
	}
	if sess.CreatedAt.IsZero() && !sess.UpdatedAt.IsZero() {
		sess.CreatedAt = sess.UpdatedAt
	}
	for i := range sess.Turns {
		if sess.Turns[i].Start < 0 {
			sess.Turns[i].Start = 0
		}
		if sess.Turns[i].Start > len(sess.History) {
			sess.Turns[i].Start = len(sess.History)
		}
	}
	return &sess, nil
}

func (s SessionStore) writeSessionFile(spaceID string, clean StoredSession) error {
	data, err := json.MarshalIndent(clean, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(s.sessionFilePath(spaceID, clean.SessionID), data)
}

func (s SessionStore) writeIndex(spaceID string, idx *SpaceSessionIndex) error {
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return writeFileAtomic(s.indexPath(spaceID), data)
}

// filePath returns the legacy v1 per-space file path (<Dir>/<sanitizedSpace>.json).
func (s SessionStore) filePath(spaceID string) string {
	return filepath.Join(s.Dir, sanitizeSpaceFilename(spaceID)+".json")
}

func (s SessionStore) spaceDir(spaceID string) string {
	return filepath.Join(s.Dir, sanitizeSpaceFilename(spaceID))
}

func (s SessionStore) indexPath(spaceID string) string {
	return filepath.Join(s.spaceDir(spaceID), "index.json")
}

func (s SessionStore) sessionFilePath(spaceID, sessionID string) string {
	return filepath.Join(s.spaceDir(spaceID), sanitizeSessionFilename(sessionID)+".json")
}

func sanitizeSessionFilename(sessionID string) string {
	name := sanitizeSpaceFilename(sessionID)
	if strings.EqualFold(name, "index") {
		sum := sha256.Sum256([]byte("session:" + sessionID))
		return "ses_" + hex.EncodeToString(sum[:6])
	}
	return name
}

func sanitizeSpaceFilename(spaceID string) string {
	trimmed := strings.TrimSpace(spaceID)
	var b strings.Builder
	needsHash := false
	for _, r := range trimmed {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
			needsHash = true
		}
	}
	base := strings.Trim(b.String(), "_")
	if len(base) > 48 {
		base = base[:48]
		needsHash = true
	}
	if base == "" || isWindowsReservedName(base) {
		needsHash = true
	}
	if !needsHash {
		return base
	}
	sum := sha256.Sum256([]byte(spaceID))
	suffix := hex.EncodeToString(sum[:6])
	if base == "" || isWindowsReservedName(base) {
		return "space_" + suffix
	}
	return base + "_" + suffix
}

func isWindowsReservedName(name string) bool {
	switch strings.ToUpper(name) {
	case "CON", "PRN", "AUX", "NUL",
		"COM1", "COM2", "COM3", "COM4", "COM5", "COM6", "COM7", "COM8", "COM9",
		"LPT1", "LPT2", "LPT3", "LPT4", "LPT5", "LPT6", "LPT7", "LPT8", "LPT9":
		return true
	default:
		return false
	}
}

func sanitizeStoredSession(src *StoredSession) StoredSession {
	out := StoredSession{
		Version:   src.Version,
		SessionID: src.SessionID,
		SpaceID:   src.SpaceID,
		Title:     DeriveSessionTitle(src),
		Mode:      src.Mode,
		CreatedAt: src.CreatedAt,
		UpdatedAt: src.UpdatedAt,
	}
	if out.Version <= 0 {
		out.Version = SessionStoreVersion
	}
	if out.Mode != "" {
		out.Mode = NormalizeMode(out.Mode)
	}
	if out.UpdatedAt.IsZero() {
		out.UpdatedAt = time.Now().UTC()
	}
	if out.CreatedAt.IsZero() {
		out.CreatedAt = out.UpdatedAt
	}

	turns := make([]StoredTurn, len(src.Turns))
	copy(turns, src.Turns)

	history := make([]Message, len(src.History))
	copy(history, src.History)

	// Cap to the most recent MaxStoredTurns turns and align History accordingly.
	if len(turns) > MaxStoredTurns {
		turns = turns[len(turns)-MaxStoredTurns:]
		cut := turns[0].Start
		switch {
		case cut > 0 && cut <= len(history):
			history = history[cut:]
			for i := range turns {
				turns[i].Start -= cut
				if turns[i].Start < 0 {
					turns[i].Start = 0
				}
			}
		case cut > len(history):
			history = nil
			for i := range turns {
				turns[i].Start = 0
			}
		}
	}

	if len(history) > 0 {
		cleanHist := make([]Message, 0, len(history))
		for _, m := range history {
			m.responses = nil
			limit := maxStoredTextBytes
			if m.Role == ToolRole {
				limit = maxStoredToolMessageBytes
			}
			m.Text = capBytes(m.Text, limit)
			m.Reasoning = capBytes(m.Reasoning, maxStoredTextBytes)
			if m.ChatReplay != nil {
				if m.ChatReplay.byteSize() > maxStoredChatReplayBytes {
					m.ChatReplay = nil
				} else {
					m.ChatReplay = m.ChatReplay.clone()
				}
			}
			if len(m.Calls) > 0 {
				calls := make([]ToolCall, len(m.Calls))
				for i, tc := range m.Calls {
					tc.Args = capBytes(tc.Args, maxStoredToolMessageBytes)
					calls[i] = tc
				}
				m.Calls = calls
			} else {
				m.Calls = nil
			}
			cleanHist = append(cleanHist, m)
		}
		out.History = cleanHist
	}

	if len(turns) > 0 {
		cleanTurns := make([]StoredTurn, 0, len(turns))
		for _, t := range turns {
			if t.Start < 0 {
				t.Start = 0
			}
			if t.Start > len(out.History) {
				t.Start = len(out.History)
			}
			t.Question = capBytes(t.Question, maxStoredTextBytes)
			t.Answer = capBytes(t.Answer, maxStoredTextBytes)
			t.Error = capBytes(t.Error, maxStoredStepResultBytes)
			if len(t.Narratives) > 0 {
				narratives := make([]StoredNarrative, len(t.Narratives))
				for i, n := range t.Narratives {
					n.Text = capBytes(n.Text, maxStoredTextBytes)
					if n.StepIndex < 0 {
						n.StepIndex = 0
					}
					narratives[i] = n
				}
				t.Narratives = narratives
			} else {
				t.Narratives = nil
			}
			if len(t.Steps) > 0 {
				steps := make([]StoredStep, len(t.Steps))
				for i, st := range t.Steps {
					st.Call.Args = capBytes(st.Call.Args, maxStoredStepResultBytes)
					st.Result = capBytes(st.Result, maxStoredStepResultBytes)
					steps[i] = st
				}
				t.Steps = steps
			} else {
				t.Steps = nil
			}
			if len(t.Actions) > 0 {
				actions := make([]StoredActionCard, len(t.Actions))
				copy(actions, t.Actions)
				t.Actions = actions
			} else {
				t.Actions = nil
			}
			cleanTurns = append(cleanTurns, t)
		}
		out.Turns = cleanTurns
	}

	return out
}

func capBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return truncateUTF8(s, maxBytes) + "\n...(truncated)"
}

func writeFileAtomic(dst string, data []byte) error {
	dir := filepath.Dir(dst)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".session-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpPath, 0o600)
	if err := os.Rename(tmpPath, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}
