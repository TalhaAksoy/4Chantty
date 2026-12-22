package tui

import (
	"context"
	"errors"
	"sort"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"

	"chantty/internal/config"
	"chantty/internal/media"
	"chantty/internal/models"
)

// Inline thumbnail pipeline.
//
// Thread view reserves a fixed cols x rows box for every image post (no layout
// jump when pixels arrive) and lazily loads thumbnails only for posts that are
// currently visible (plus one post of buffer above and below). At most two
// media jobs run at once, all inside tea.Cmd goroutines through
// media.Manager's LRU + disk cache. The 4chan JSON API limiter is never
// involved.
//
// Protocols:
//   - halfblocks: rendered as ordinary cell text inside the reserved box.
//   - kitty: Unicode Placeholder cells (U+10EEEE) with a per-thread
//     postNo -> image ID map in a dedicated ID range (0x200000..0x3FFFFF),
//     separate from full overlay IDs (0x600000+). Transmit control is queued
//     once when the render completes; deletes are queued whenever the
//     placements are torn down (leave thread, switch board/thread, disable
//     inline thumbnails, reveal toggles, resize/re-render, refresh removing
//     posts, quit).
//   - iterm2/sixel: raw pixel escapes are unsafe inside a scrolling multi-post
//     viewport, so inline thumbnails automatically use halfblocks instead.
//     The full-screen image overlay still uses the configured protocol.
//   - disabled: no inline boxes at all (text-only metadata as before).

const (
	// inlineFetchConcurrency caps concurrent inline media jobs (loads and
	// renders combined), which also caps concurrent thumbnail downloads.
	inlineFetchConcurrency = 2
	// inlineKittyIDBase..inlineKittyIDMax is the inline-only Kitty image ID
	// range. Overlay IDs start at overlayKittyIDBase (see overlays.go).
	inlineKittyIDBase = 0x200000
	inlineKittyIDMax  = 0x3FFFFF
	// overlayKittyIDBase is the start of the full-screen image overlay range.
	overlayKittyIDBase = 0x600000
	overlayKittyIDSpan = 0x1FFFFF
)

type inlinePhase uint8

const (
	inlineIdle inlinePhase = iota
	inlineQueued
	inlineLoading
	inlineLoaded
	inlineRendering
	inlineReady
	inlineFailed
)

func (p inlinePhase) String() string {
	switch p {
	case inlineIdle:
		return "idle"
	case inlineQueued:
		return "queued"
	case inlineLoading:
		return "loading"
	case inlineLoaded:
		return "loaded"
	case inlineRendering:
		return "rendering"
	case inlineReady:
		return "ready"
	case inlineFailed:
		return "failed"
	default:
		return "unknown"
	}
}

// inlineThumb is the per-post inline thumbnail state.
type inlineThumb struct {
	postNo int
	url    string
	phase  inlinePhase

	img      *media.Image
	content  string // raw RenderOverlay content (cell grid or half blocks)
	cols     int
	rows     int
	protocol media.Protocol

	kittyID     int // inline-range ID (Kitty only)
	kittyActive bool
	err         error
	errText     string
}

// inlineFailureLabel returns the short inline-box label for a failed load:
// "conn reset", "timeout", "HTTP 403" or "load err".
func inlineFailureLabel(ent *inlineThumb) string {
	if ent == nil {
		return "load err"
	}
	if ent.err != nil {
		return media.FailureLabel(ent.err)
	}
	if ent.errText != "" {
		return media.FailureLabel(errors.New(ent.errText))
	}
	return "load err"
}

// selectedInlineFailure returns the selected post's failed inline entry, if
// any. It is used to surface the full error in the footer.
func (m *Model) selectedInlineFailure() *inlineThumb {
	t := &m.thread
	if m.view != viewThread || !t.loaded || t.selected < 0 || t.selected >= len(t.posts) {
		return nil
	}
	ent := t.inline[t.posts[t.selected].No]
	if ent == nil || ent.phase != inlineFailed {
		return nil
	}
	return ent
}

// syncInlineErrorFooter shows the selected post's full inline load error in
// the footer, clearing the previous inline error status when selecting away.
func (m *Model) syncInlineErrorFooter() {
	if ent := m.selectedInlineFailure(); ent != nil && ent.errText != "" {
		m.setStatus(ent.errText, statusErr)
		m.inlineErrStatus = ent.errText
		return
	}
	if m.inlineErrStatus != "" && m.status == m.inlineErrStatus {
		m.setStatus("", statusInfo)
	}
	m.inlineErrStatus = ""
}

// inlineResetHintThreshold is the number of conn-reset failures in the current
// thread that triggers the one-time proxy/mirror hint.
const inlineResetHintThreshold = 3

// connResetCount counts failed inline thumbnails in the current thread whose
// cause is a connection reset.
func (m *Model) connResetCount() int {
	n := 0
	for _, e := range m.thread.inline {
		if e != nil && e.phase == inlineFailed && inlineFailureLabel(e) == "conn reset" {
			n++
		}
	}
	return n
}

// maybeShowResetHint shows a single concise hint when at least three visible
// thumbnails hit connection resets. It never replaces a real error: if the
// selected post's full error footer or any error status is active, the hint
// waits until the error is no longer on screen.
func (m *Model) maybeShowResetHint() {
	t := &m.thread
	if t.inlineResetHintShown || m.view != viewThread || !t.loaded || m.overlay != overlayNone {
		return
	}
	if m.connResetCount() < inlineResetHintThreshold {
		return
	}
	if m.inlineErrorFooterLines() != nil || m.selectedInlineFailure() != nil || m.statusK == statusErr {
		return
	}
	m.setStatus("Repeated i.4cdn.org resets — press I to hide thumbs, or set HTTPS_PROXY / [media] image_base_url (docs/CONFIGURATION.md)", statusInfo)
	t.inlineResetHintShown = true
}

// resetFailedInline drops failed inline entries so the lazy pipeline retries
// them (used by refresh; thread re-entry already resets all inline state).
func (m *Model) resetFailedInline() {
	t := &m.thread
	if len(t.inline) == 0 {
		return
	}
	var failed []int
	for no, e := range t.inline {
		if e.phase == inlineFailed {
			if e.kittyActive {
				m.queueControl(media.KittyDelete(e.kittyID))
			}
			failed = append(failed, no)
		}
	}
	sort.Ints(failed)
	for _, no := range failed {
		delete(t.inline, no)
	}
	if len(failed) > 0 && m.inlineErrStatus != "" && m.status == m.inlineErrStatus {
		m.setStatus("", statusInfo)
		m.inlineErrStatus = ""
	}
}

// inlineSignature captures every input that changes inline layout/rendering.
// When it changes, all inline placements are deleted and rebuilt.
type inlineSignature struct {
	enabled  bool
	protocol media.Protocol
	width    int
	cols     int
	rows     int
	reveal   bool
	threadNo int
	board    string
}

// inlineProtocol resolves the protocol used for inline thumbnails: the
// configured protocol, except that raw iTerm2/sixel fall back to halfblocks
// inside the scrolling thread viewport.
func (m *Model) inlineProtocol() media.Protocol {
	p := m.media.Protocol(m.cfg.ImageProtocol)
	if p == media.ITerm2 || p == media.Sixel {
		return media.Halfblocks
	}
	return p
}

// inlineThumbSize returns the reserved cell box for inline thumbnails:
// rows comes from [media] inline_thumb_rows (clamped 4..12) and cols is three
// cells per row (an 18x6 box by default, close to 4chan's 250x140 thumbnail
// aspect ratio in half-block cells).
func (m *Model) inlineThumbSize() (cols, rows int) {
	rows = clampInt(m.cfg.Media.InlineThumbRows, config.MinInlineThumbRows, config.MaxInlineThumbRows)
	return rows * 3, rows
}

// inlineBoxEnabled reports whether the reserved thumbnail box should be drawn
// for image posts (disabled protocol and disabled setting both mean text-only).
func (m *Model) inlineBoxEnabled() bool {
	return m.cfg.Media.InlineThumbnails && m.inlineProtocol() != media.Disabled
}

func (m *Model) currentInlineSignature() inlineSignature {
	cols, rows := m.inlineThumbSize()
	t := &m.thread
	return inlineSignature{
		enabled:  m.cfg.Media.InlineThumbnails,
		protocol: m.inlineProtocol(),
		width:    m.width,
		cols:     cols,
		rows:     rows,
		reveal:   m.cfg.RevealSpoilers,
		threadNo: t.no,
		board:    t.board,
	}
}

// resetInlineState drops every inline entry and invalidates in-flight async
// results by bumping the thread generation. Active Kitty placements are
// deleted in deterministic post-number order.
func (m *Model) resetInlineState(deleteKitty bool) {
	t := &m.thread
	if deleteKitty && len(t.inline) > 0 {
		nos := make([]int, 0, len(t.inline))
		for no, e := range t.inline {
			if e.kittyActive {
				nos = append(nos, no)
			}
		}
		sort.Ints(nos)
		for _, no := range nos {
			m.queueControl(media.KittyDelete(t.inline[no].kittyID))
		}
	}
	t.inlineGen++
	t.inline = make(map[int]*inlineThumb)
	t.inlineQueue = nil
	t.inlineJobs = 0
	t.inlineKittyIDs = make(map[int]int)
	t.inlineKittySeq = 0
	t.inlineSig = inlineSignature{}
	if m.inlineErrStatus != "" && m.status == m.inlineErrStatus {
		m.setStatus("", statusInfo)
	}
	m.inlineErrStatus = ""
}

// syncInlineState compares the current layout/config signature with the one
// the thread's inline state was built for and tears everything down when it
// differs (resize, inline toggle, protocol change, spoiler reveal, rows).
func (m *Model) syncInlineState() {
	t := &m.thread
	if m.view != viewThread || !t.loaded {
		return
	}
	sig := m.currentInlineSignature()
	if t.inlineSig == sig {
		return
	}
	had := len(t.inline) > 0 || len(t.inlineQueue) > 0 || t.inlineJobs > 0
	m.resetInlineState(true)
	t.inlineSig = sig
	if had {
		m.renderThread()
		m.scrollThreadToSelected(false)
	}
}

// pruneInlinePosts removes inline entries whose posts disappeared after a
// refresh, deleting their Kitty placements. In-flight jobs for removed posts
// are tolerated: their results are ignored and the job counter is restored.
func (m *Model) pruneInlinePosts() {
	t := &m.thread
	if len(t.inline) == 0 {
		return
	}
	present := make(map[int]bool, len(t.posts))
	for _, p := range t.posts {
		present[p.No] = true
	}
	var removed []*inlineThumb
	for no, e := range t.inline {
		if !present[no] {
			removed = append(removed, e)
			delete(t.inline, no)
		}
	}
	sort.Slice(removed, func(i, j int) bool { return removed[i].postNo < removed[j].postNo })
	for _, e := range removed {
		if e.kittyActive {
			m.queueControl(media.KittyDelete(e.kittyID))
		}
	}
}

// inlineKittyIDFor returns the dedicated inline-range Kitty image ID assigned
// to post no. IDs are stable for the lifetime of the inline state and never
// collide with full overlay IDs.
func (m *Model) inlineKittyIDFor(no int) int {
	t := &m.thread
	if t.inlineKittyIDs == nil {
		t.inlineKittyIDs = make(map[int]int)
	}
	if id, ok := t.inlineKittyIDs[no]; ok {
		return id
	}
	span := inlineKittyIDMax - inlineKittyIDBase + 1
	id := inlineKittyIDBase + (t.inlineKittySeq % span)
	t.inlineKittySeq++
	t.inlineKittyIDs[no] = id
	return id
}

// inlineVisibleIndices returns the post indices intersecting the viewport
// plus one buffering post above and below.
func (m *Model) inlineVisibleIndices() []int {
	t := &m.thread
	if len(t.posts) == 0 || len(t.lineStarts) == 0 || t.vp.Height <= 0 {
		return nil
	}
	top := clampInt(t.vp.YOffset, 0, maxInt(0, t.totalLines-1))
	bottom := clampInt(t.vp.YOffset+maxInt(1, t.vp.Height)-1, 0, maxInt(0, t.totalLines-1))
	first := m.postIndexAtLine(top)
	last := m.postIndexAtLine(bottom)
	if first < 0 {
		first = 0
	}
	if last < first {
		last = first
	}
	if first > 0 {
		first--
	}
	if last < len(t.posts)-1 {
		last++
	}
	out := make([]int, 0, last-first+1)
	for i := first; i <= last && i < len(t.posts); i++ {
		out = append(out, i)
	}
	return out
}

// inlineEligible reports whether post idx may show/fetch an inline thumbnail:
// it must have a thumbnail URL, not be a masked spoiler image, and not be a
// currently collapsed filtered reply.
func (m *Model) inlineEligible(idx int, p models.Post) bool {
	if !p.HasImage() {
		return false
	}
	if p.Spoiler && !m.cfg.RevealSpoilers {
		return false
	}
	t := &m.thread
	if idx > 0 && idx != t.selected && m.cfg.FilterReplies && len(m.lib.WordFilters)+len(m.lib.SubjectFilters) > 0 {
		if _, hidden := m.lib.FilterReason(p.Sub, p.Parsed.Text(true)); hidden {
			return false
		}
	}
	thumb, _ := m.provider.ImageURLs(t.board, p)
	return thumb != ""
}

// hasInt reports whether xs contains v.
func hasInt(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

func (m *Model) inlineLoadCmd(gen, postNo int, url string) tea.Cmd {
	mgr := m.media
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		img, err := mgr.Load(ctx, url)
		return inlineThumbLoadedMsg{gen: gen, postNo: postNo, url: url, img: img, err: err}
	}
}

func (m *Model) inlineRenderCmd(gen, postNo int, url string, img *media.Image, proto media.Protocol, imageID, cols, rows int) tea.Cmd {
	mgr := m.media
	setting := string(proto)
	return func() tea.Msg {
		out, err := mgr.RenderOverlay(img, setting, imageID, cols, rows)
		return inlineThumbRenderedMsg{
			gen:      gen,
			postNo:   postNo,
			url:      url,
			protocol: out.Protocol,
			cols:     cols,
			rows:     rows,
			content:  out.Content,
			control:  out.Control,
			err:      err,
		}
	}
}

func (m *Model) onInlineLoaded(msg inlineThumbLoadedMsg) tea.Cmd {
	t := &m.thread
	if msg.gen != t.inlineGen {
		return nil
	}
	if t.inlineJobs > 0 {
		t.inlineJobs--
	}
	ent := t.inline[msg.postNo]
	if ent == nil || ent.url != msg.url || ent.phase != inlineLoading {
		return nil
	}
	if msg.err != nil {
		ent.phase = inlineFailed
		ent.err = msg.err
		ent.errText = msg.err.Error()
		m.renderThread()
		if m.overlay == overlayNone {
			m.syncInlineErrorFooter()
		}
		return nil
	}
	ent.img = msg.img
	ent.phase = inlineLoaded
	if m.overlay == overlayNone {
		m.syncInlineErrorFooter()
	}
	// The Update wrapper's inline pipeline starts the render job (and the
	// next queued fetch) after this handler returns.
	return nil
}

func (m *Model) onInlineRendered(msg inlineThumbRenderedMsg) tea.Cmd {
	t := &m.thread
	if msg.gen != t.inlineGen {
		return nil
	}
	if t.inlineJobs > 0 {
		t.inlineJobs--
	}
	ent := t.inline[msg.postNo]
	if ent == nil || ent.url != msg.url || ent.phase != inlineRendering {
		return nil
	}
	if msg.err != nil {
		ent.phase = inlineFailed
		ent.err = msg.err
		ent.errText = msg.err.Error()
		m.renderThread()
		if m.overlay == overlayNone {
			m.syncInlineErrorFooter()
		}
		return nil
	}
	ent.content = msg.content
	ent.protocol = msg.protocol
	ent.cols = msg.cols
	ent.rows = msg.rows
	ent.phase = inlineReady
	if msg.protocol == media.Kitty {
		// One transmit + virtual placement per post, emitted ahead of the
		// frame that carries this post's U+10EEEE placeholder cells.
		ent.kittyActive = true
		m.queueControl(msg.control)
	}
	m.renderThread()
	if m.overlay == overlayNone {
		m.syncInlineErrorFooter()
	}
	return nil
}

// afterUpdateInline runs after every Update: it keeps inline state in sync
// with layout/config changes and then advances the lazy fetch/render queue.
func (m *Model) afterUpdateInline() tea.Cmd {
	if m.quitting || m.view != viewThread || !m.thread.loaded {
		return nil
	}
	m.syncInlineState()
	if m.overlay != overlayNone {
		return nil
	}
	return m.pumpInlinePipeline()
}

// pumpInlinePipeline registers visible eligible posts and starts at most
// inlineFetchConcurrency load/render jobs. It never performs I/O itself.
func (m *Model) pumpInlinePipeline() tea.Cmd {
	t := &m.thread
	if !m.cfg.Media.InlineThumbnails {
		return nil
	}
	proto := m.inlineProtocol()
	if proto == media.Disabled {
		return nil
	}
	cols, rows := m.inlineThumbSize()
	visible := m.inlineVisibleIndices()
	if len(visible) == 0 {
		return nil
	}
	if t.inline == nil {
		t.inline = make(map[int]*inlineThumb)
	}

	for _, idx := range visible {
		p := t.posts[idx]
		if !m.inlineEligible(idx, p) {
			continue
		}
		ent := t.inline[p.No]
		if ent == nil {
			thumb, _ := m.provider.ImageURLs(t.board, p)
			if thumb == "" {
				continue
			}
			ent = &inlineThumb{postNo: p.No, url: thumb, phase: inlineIdle, cols: cols, rows: rows, protocol: proto}
			t.inline[p.No] = ent
		}
		if ent.phase == inlineIdle {
			ent.phase = inlineQueued
			t.inlineQueue = append(t.inlineQueue, p.No)
		}
	}

	var cmds []tea.Cmd
	for t.inlineJobs < inlineFetchConcurrency {
		// Prefer rendering already-decoded images (no network) before
		// starting another fetch.
		startedRender := false
		for _, idx := range visible {
			p := t.posts[idx]
			if !m.inlineEligible(idx, p) {
				continue
			}
			ent := t.inline[p.No]
			if ent == nil || ent.phase != inlineLoaded || ent.img == nil {
				continue
			}
			id := 0
			if proto == media.Kitty {
				id = m.inlineKittyIDFor(p.No)
			}
			ent.kittyID = id
			ent.cols, ent.rows = cols, rows
			ent.protocol = proto
			ent.phase = inlineRendering
			t.inlineJobs++
			cmds = append(cmds, m.inlineRenderCmd(t.inlineGen, p.No, ent.url, ent.img, proto, id, cols, rows))
			startedRender = true
			break
		}
		if startedRender {
			continue
		}
		// Then start one queued fetch, skipping entries that scrolled away or
		// became ineligible (masked spoiler, collapsed filtered reply, ...).
		startedLoad := false
		for len(t.inlineQueue) > 0 {
			no := t.inlineQueue[0]
			t.inlineQueue = t.inlineQueue[1:]
			ent := t.inline[no]
			if ent == nil || ent.phase != inlineQueued {
				continue
			}
			idx := m.findPostIndex(no)
			if idx < 0 || !hasInt(visible, idx) || !m.inlineEligible(idx, t.posts[idx]) {
				ent.phase = inlineIdle
				continue
			}
			ent.phase = inlineLoading
			t.inlineJobs++
			cmds = append(cmds, m.inlineLoadCmd(t.inlineGen, no, ent.url))
			startedLoad = true
			break
		}
		if !startedLoad {
			break
		}
	}
	if len(cmds) == 0 {
		return nil
	}
	return tea.Batch(cmds...)
}

// inlineHasActiveKitty reports whether any inline Kitty placement is on screen.
func (m *Model) inlineHasActiveKitty() bool {
	for _, e := range m.thread.inline {
		if e.kittyActive {
			return true
		}
	}
	return false
}

// cleanupInlineBeforeQuit deletes all active inline Kitty placements and
// re-renders the thread without placeholder cells so the final frame carries
// only the delete commands.
func (m *Model) cleanupInlineBeforeQuit() {
	if m.view != viewThread {
		return
	}
	m.resetInlineState(true)
	if m.thread.loaded {
		m.renderThread()
	}
}

// inlineReadyLines returns the rendered thumbnail lines fitted to the fixed
// cols x rows box, or ok=false when no ready thumbnail exists for the current
// protocol/size.
func (m *Model) inlineReadyLines(p models.Post, s st, cols, rows int) ([]string, bool) {
	ent := m.thread.inline[p.No]
	if ent == nil || ent.phase != inlineReady || ent.content == "" {
		return nil, false
	}
	if ent.protocol != m.inlineProtocol() || ent.cols != cols || ent.rows != rows {
		return nil, false
	}
	raw := strings.Split(ent.content, "\n")
	if len(raw) > rows {
		raw = raw[:rows]
	}
	fitted := make([]string, rows)
	for i := 0; i < rows; i++ {
		if i < len(raw) && raw[i] != "" {
			fitted[i] = padTo(raw[i], cols, s.plain())
		} else {
			fitted[i] = s.spaces(cols)
		}
	}
	return fitted, true
}

// inlinePlaceholderLines builds a fixed cols x rows placeholder box. Masked
// boxes (spoilered images) are filled with blocks and labelled; loading boxes
// are a bordered empty box with a short label. Every line spans exactly cols
// cells so replacing the box with a thumbnail never shifts layout.
func inlinePlaceholderLines(cols, rows int, label string, s st, masked, failedSelected bool) []string {
	if cols < 8 {
		cols = 8
	}
	if rows < 2 {
		rows = 2
	}
	inner := cols - 2
	border := s.border()
	fill := s.plain()
	labelStyle := s.muted()
	fillChar := " "
	if masked {
		border = s.yellow()
		fill = s.spoiler().Bold(true)
		labelStyle = s.yellow().Bold(true)
		fillChar = "▒"
	} else if failedSelected {
		// On a selected post the regular border/muted colors can blend into
		// the selection background. Use the theme's selection foreground for a
		// high-contrast border and bold label; in the mono theme the style set
		// already carries reverse video, so the box stays crisp there too.
		border = s.selFG()
		labelStyle = s.selFG().Bold(true)
	}
	lines := make([]string, rows)
	lines[0] = border.Render("┌" + strings.Repeat("─", inner) + "┐")
	midRow := rows / 2
	// Center vertically inside the inner rows.
	innerTop := 1
	innerRows := rows - 2
	if innerRows > 0 {
		midRow = innerTop + (innerRows-1)/2
	}
	for r := 1; r < rows-1; r++ {
		line := s.plain().Render(strings.Repeat(fillChar, inner))
		if masked {
			line = fill.Render(strings.Repeat(fillChar, inner))
		}
		if r == midRow && label != "" {
			lbl := truncate(" "+label+" ", inner)
			lw := runewidth.StringWidth(lbl)
			left := (inner - lw) / 2
			right := inner - lw - left
			line = fill.Render(strings.Repeat(fillChar, left)) + labelStyle.Render(lbl) + fill.Render(strings.Repeat(fillChar, right))
		}
		lines[r] = border.Render("│") + line + border.Render("│")
	}
	lines[rows-1] = border.Render("└" + strings.Repeat("─", inner) + "┘")
	return lines
}
