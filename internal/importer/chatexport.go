package importer

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/eleboucher/memini/internal/memory"
)

// The ChatGPT and Claude account exports (Settings → export data) each hold a
// conversations.json: a JSON array of conversations. Neither vendor publishes
// a schema; the fields read here are the ones open-source importers of both
// formats agree on, and every one is optional so a changed export drops data
// instead of failing the import. Like the claude-code source, each
// user→assistant exchange becomes one episodic memory.

// Values the two exports share.
const (
	roleUser      = "user"
	roleAssistant = "assistant"
	blockText     = "text"
	metaSource    = "source"
)

// exchangeContent is the stored text of one user→assistant exchange, each
// side bounded so a pasted file does not become a multi-megabyte memory.
func exchangeContent(user, asst string) string {
	return "user: " + truncateRunes(user, maxExchangeBytes) +
		"\nassistant: " + truncateRunes(asst, maxExchangeBytes)
}

// chatTurn is one visible message of a conversation, in order.
type chatTurn struct {
	user bool
	text string
	at   time.Time
}

// exchangeRecords pairs each user turn with the assistant text that follows it
// and emits one episodic Record per answered exchange. convID keys the
// deterministic IDs, so re-importing the same export is idempotent.
func exchangeRecords(src Source, convID, title string, turns []chatTurn) []Record {
	var (
		recs    []Record
		user    string
		at      time.Time
		asst    []string
		pending bool
	)
	flush := func() {
		if !pending {
			return
		}
		pending = false
		reply := strings.TrimSpace(strings.Join(asst, "\n"))
		if strings.TrimSpace(user) == "" || reply == "" {
			return
		}
		meta := map[string]any{
			"session_id": convID,
			metaSource:   string(src),
		}
		if title != "" {
			meta["title"] = title
		}
		if !at.IsZero() {
			meta["timestamp"] = at.Format(time.RFC3339)
		}
		recs = append(recs, Record{
			ID:        fmt.Sprintf("%s:%s:%04d", src, convID, len(recs)),
			Tier:      memory.TierEpisodic,
			Content:   exchangeContent(user, reply),
			Tags:      []string{string(src)},
			Metadata:  meta,
			CreatedAt: at,
			ExpiresAt: episodicExpiry(),
		})
	}
	for _, t := range turns {
		if t.user {
			flush() // a new user turn closes the previous exchange
			user, at, asst, pending = t.text, t.at, nil, true
			continue
		}
		if pending {
			asst = append(asst, t.text)
		}
	}
	flush()
	return recs
}

// chatgptConversation is the subset of a ChatGPT export conversation we read.
// A conversation is a tree: editing a prompt or regenerating a reply adds a
// branch, and current_node names the end of the branch the user saw last.
type chatgptConversation struct {
	ID             string                 `json:"id"`
	ConversationID string                 `json:"conversation_id"`
	Title          string                 `json:"title"`
	CurrentNode    string                 `json:"current_node"`
	Mapping        map[string]chatgptNode `json:"mapping"`
}

type chatgptNode struct {
	Parent   string   `json:"parent"`
	Children []string `json:"children"`
	Message  *struct {
		Author struct {
			Role string `json:"role"`
		} `json:"author"`
		CreateTime float64 `json:"create_time"`
		Recipient  string  `json:"recipient"`
		Content    struct {
			ContentType string            `json:"content_type"`
			Parts       []json.RawMessage `json:"parts"`
		} `json:"content"`
		Metadata struct {
			Hidden        bool `json:"is_visually_hidden_from_conversation"`
			UserSystemMsg bool `json:"is_user_system_message"`
		} `json:"metadata"`
	} `json:"message"`
}

// currentBranch returns the node ids from the first message to current_node,
// leaving out abandoned edits and regenerations. Without a usable current_node
// it walks down from the root taking the last (newest) child at each step.
func (c chatgptConversation) currentBranch() []string {
	seen := map[string]bool{}
	var branch []string
	if _, ok := c.Mapping[c.CurrentNode]; ok {
		for id := c.CurrentNode; id != "" && !seen[id]; id = c.Mapping[id].Parent {
			if _, ok := c.Mapping[id]; !ok {
				break
			}
			seen[id] = true
			branch = append(branch, id)
		}
		for i, j := 0, len(branch)-1; i < j; i, j = i+1, j-1 {
			branch[i], branch[j] = branch[j], branch[i]
		}
		return branch
	}
	ids := make([]string, 0, len(c.Mapping))
	for id := range c.Mapping {
		ids = append(ids, id)
	}
	sort.Strings(ids) // a stable pick when several nodes have no parent
	var id string
	for _, cand := range ids {
		if _, ok := c.Mapping[c.Mapping[cand].Parent]; !ok {
			id = cand
			break
		}
	}
	for id != "" && !seen[id] {
		node, ok := c.Mapping[id]
		if !ok {
			break
		}
		seen[id] = true
		branch = append(branch, id)
		id = ""
		if n := len(node.Children); n > 0 {
			id = node.Children[n-1]
		}
	}
	return branch
}

func (c chatgptConversation) turns() []chatTurn {
	var turns []chatTurn
	for _, id := range c.currentBranch() {
		m := c.Mapping[id].Message
		if m == nil {
			continue
		}
		role := m.Author.Role
		if role != roleUser && role != roleAssistant {
			continue // system and tool messages
		}
		// Custom instructions are stored as a hidden user message.
		if m.Metadata.Hidden || m.Metadata.UserSystemMsg {
			continue
		}
		// An assistant message addressed to a tool is a tool call, not a reply.
		if role == roleAssistant && m.Recipient != "" && m.Recipient != "all" {
			continue
		}
		if ct := m.Content.ContentType; ct != blockText && ct != "multimodal_text" {
			continue // code sent to tools, tool output, reasoning
		}
		var parts []string
		for _, raw := range m.Content.Parts {
			var s string // an image or file part is an object, not a string
			if json.Unmarshal(raw, &s) == nil && strings.TrimSpace(s) != "" {
				parts = append(parts, s)
			}
		}
		if len(parts) == 0 {
			continue
		}
		var at time.Time
		if m.CreateTime > 0 {
			at = time.Unix(int64(m.CreateTime), 0).UTC()
		}
		turns = append(turns, chatTurn{user: role == roleUser, text: strings.Join(parts, "\n"), at: at})
	}
	return turns
}

// parseChatGPT parses a ChatGPT export's conversations.json.
func parseChatGPT(data []byte) ([]Record, error) {
	var convs []chatgptConversation
	if err := json.Unmarshal(data, &convs); err != nil {
		return nil, fmt.Errorf("chatgpt: want the export's conversations.json (a JSON array of conversations): %w", err)
	}
	var recs []Record
	matched := false
	for i, c := range convs {
		if c.Mapping == nil {
			continue
		}
		matched = true
		id := firstNonEmpty(c.ConversationID, c.ID, fmt.Sprintf("conversation-%d", i))
		recs = append(recs, exchangeRecords(SourceChatGPT, id, strings.TrimSpace(c.Title), c.turns())...)
	}
	if len(convs) > 0 && !matched {
		return nil, fmt.Errorf("chatgpt: no conversation in the file has a \"mapping\"; is this a ChatGPT export's conversations.json?")
	}
	return recs, nil
}

// claudeConversation is the subset of a Claude export conversation we read.
type claudeConversation struct {
	UUID         string           `json:"uuid"`
	Name         string           `json:"name"`
	ChatMessages *[]claudeMessage `json:"chat_messages"`
}

type claudeMessage struct {
	Sender    string `json:"sender"`
	Text      string `json:"text"`
	CreatedAt string `json:"created_at"`
	Content   []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

// parseClaude parses a Claude export's conversations.json.
func parseClaude(data []byte) ([]Record, error) {
	var convs []claudeConversation
	if err := json.Unmarshal(data, &convs); err != nil {
		return nil, fmt.Errorf("claude: want the export's conversations.json (a JSON array of conversations): %w", err)
	}
	var recs []Record
	matched := false
	for i, c := range convs {
		if c.ChatMessages == nil {
			continue
		}
		matched = true
		var turns []chatTurn
		for _, m := range *c.ChatMessages {
			if m.Sender != "human" && m.Sender != roleAssistant {
				continue
			}
			// Newer exports carry typed content blocks (text, thinking, tool
			// use) and repeat the text blocks in "text"; older ones have only
			// "text".
			var blocks []string
			for _, b := range m.Content {
				if b.Type == blockText && strings.TrimSpace(b.Text) != "" {
					blocks = append(blocks, b.Text)
				}
			}
			text := strings.Join(blocks, "\n\n")
			if text == "" {
				text = m.Text
			}
			if strings.TrimSpace(text) == "" {
				continue
			}
			turns = append(turns, chatTurn{user: m.Sender == "human", text: text, at: parseTime(m.CreatedAt)})
		}
		id := firstNonEmpty(c.UUID, fmt.Sprintf("conversation-%d", i))
		recs = append(recs, exchangeRecords(SourceClaude, id, strings.TrimSpace(c.Name), turns)...)
	}
	if len(convs) > 0 && !matched {
		return nil, fmt.Errorf("claude: no conversation in the file has \"chat_messages\"; is this a Claude export's conversations.json?")
	}
	return recs, nil
}

// claudeCodeMemoryIndex is the index file of an auto-memory directory. It
// holds one pointer line per topic file, so it is not imported itself.
const claudeCodeMemoryIndex = "MEMORY.md"

// LoadClaudeCodeMemory reads one Claude Code auto-memory directory
// (~/.claude/projects/<project>/memory/ by default): each topic file becomes
// one durable semantic memory, stored as written. The records carry no
// namespace: the <project> folder name is derived from the repository path
// and cannot be turned back into one reliably, so the caller's namespace
// applies. IDs are content-addressed, so re-importing an unchanged file is a
// duplicate and an edited file imports as a new memory.
func LoadClaudeCodeMemory(dir string) ([]Record, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var recs []Record
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".md") || name == claudeCodeMemoryIndex {
			continue
		}
		path := filepath.Join(dir, name)
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		content := strings.TrimSpace(string(data))
		if content == "" {
			continue
		}
		rec := Record{
			Tier:     memory.TierSemantic,
			Content:  content,
			Tags:     []string{string(SourceClaudeCodeMemory)},
			Metadata: map[string]any{metaSource: string(SourceClaudeCodeMemory), "file": name},
		}
		if info, err := e.Info(); err == nil {
			rec.CreatedAt = info.ModTime().UTC()
		}
		recs = append(recs, rec)
	}
	if len(recs) == 0 {
		return nil, fmt.Errorf("claude-code-memory: no topic files (*.md other than %s) in %s; "+
			"pass one project's memory directory, e.g. ~/.claude/projects/<project>/memory", claudeCodeMemoryIndex, dir)
	}
	return recs, nil
}
