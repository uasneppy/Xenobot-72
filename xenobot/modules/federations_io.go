package modules

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/PaulSonOfLars/gotgbot/v2"
	log "github.com/sirupsen/logrus"

	"github.com/uasneppy/Xenobot-72/xenobot/db/federations"
	"github.com/uasneppy/Xenobot-72/xenobot/db/models"
	"github.com/uasneppy/Xenobot-72/xenobot/i18n"
)

var errTelegramFileTooLarge = fmt.Errorf("file too large")

// errFedBanFileTooLong is returned by the ban list parsers for a file with more than
// federations.MaxImportBans usable rows. They stop reading at that row, so a 10 MB file of
// short rows is never held in memory as millions of bans.
var errFedBanFileTooLong = fmt.Errorf("fban list over the row limit")

// parseFedBanFile reads a ban list: JSON (an array, or one object per line) by file name,
// CSV otherwise. Rows without a positive user ID are left out; more than
// federations.MaxImportBans of the others returns errFedBanFileTooLong.
func parseFedBanFile(name string, data []byte) ([]models.FederationBan, error) {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".json"), strings.HasSuffix(lower, ".jsonl"), strings.HasSuffix(lower, ".ndjson"):
		return parseFedBanJSON(data)
	default:
		return parseFedBanCSV(data)
	}
}

// fedBanLineMax is the longest line of a CSV ban list in bytes: an ID and a reason fit many times over.
const fedBanLineMax = 32 * 1024

// maxFedBanFileSize is the largest ban list; federations.MaxImportBans rows with ordinary reasons fit.
const maxFedBanFileSize = 4 * 1024 * 1024

// csvLinesWithin reports whether no line of data is longer than limit. The CSV reader builds every
// field of a line before a row can be refused, so a file that is one line of commas must stop here.
func csvLinesWithin(data []byte, limit int) bool {
	for len(data) > 0 {
		end := bytes.IndexByte(data, '\n')
		if end < 0 {
			end = len(data) - 1
		}
		if end > limit {
			return false
		}
		data = data[end+1:]
	}
	return true
}

func parseFedBanCSV(data []byte) ([]models.FederationBan, error) {
	if !csvLinesWithin(data, fedBanLineMax) {
		return nil, fmt.Errorf("csv line over the length limit")
	}
	reader := csv.NewReader(bytes.NewReader(data))
	reader.TrimLeadingSpace = true
	reader.FieldsPerRecord = -1
	first, err := reader.Read()
	if err == io.EOF {
		return nil, fmt.Errorf("empty csv")
	}
	if err != nil {
		return nil, err
	}
	idIdx, reasonIdx := -1, -1
	for i, col := range first {
		switch strings.ToLower(strings.TrimSpace(col)) {
		case "id", "user_id", "userid":
			idIdx = i
		case "reason":
			reasonIdx = i
		}
	}
	out := make([]models.FederationBan, 0)
	add := func(rec []string) {
		if idIdx >= len(rec) {
			return
		}
		userID, err := strconv.ParseInt(strings.TrimSpace(rec[idIdx]), 10, 64)
		if err != nil || userID <= 0 {
			return
		}
		reason := ""
		if reasonIdx >= 0 && reasonIdx < len(rec) {
			reason = strings.TrimSpace(unescapeCSVText(strings.TrimSpace(rec[reasonIdx])))
		}
		out = append(out, models.FederationBan{UserID: userID, Reason: reason})
	}
	if idIdx < 0 {
		// No header row: the first column is the ID and the first row is data.
		idIdx = 0
		add(first)
	}
	for {
		rec, err := reader.Read()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		add(rec)
		if len(out) > federations.MaxImportBans {
			return nil, errFedBanFileTooLong
		}
	}
	return out, nil
}

func parseFedBanJSON(data []byte) ([]models.FederationBan, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("empty json")
	}
	decoder := json.NewDecoder(bytes.NewReader(trimmed))
	out := make([]models.FederationBan, 0)
	// A JSON array is read one element at a time, like the lines of a JSONL file, so a list
	// over the limit stops the read instead of being held whole.
	array := trimmed[0] == '['
	if array {
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
	}
	for !array || decoder.More() {
		var row fedBanRow
		if err := decoder.Decode(&row); err != nil {
			if err == io.EOF && !array {
				break
			}
			return nil, err
		}
		if ban, ok := row.ban(); ok {
			out = append(out, ban)
			if len(out) > federations.MaxImportBans {
				return nil, errFedBanFileTooLong
			}
		}
	}
	if array {
		// The closing bracket, then nothing: a cut-off list or text after it is a bad file.
		if _, err := decoder.Token(); err != nil {
			return nil, err
		}
		if _, err := decoder.Token(); err != io.EOF {
			return nil, fmt.Errorf("unexpected data after the json list")
		}
	}
	return out, nil
}

// fedBanRow is one ban of a JSON list. Only these fields are decoded: whatever else a row holds is
// skipped without being built, so a small file cannot unfold into a large tree.
type fedBanRow struct {
	UserID fedBanID   `json:"user_id"`
	ID     fedBanID   `json:"id"`
	Reason fedBanText `json:"reason"`
}

// fedBanID is a user ID written as a number or as a string; anything else reads as absent.
type fedBanID struct {
	present bool
	value   int64
}

func (id *fedBanID) UnmarshalJSON(raw []byte) error {
	*id = fedBanID{present: true}
	text := string(raw[:min(len(raw), 40)])
	if len(raw) > 40 || text == "" {
		return nil
	}
	if text[0] == '"' {
		var quoted string
		if err := json.Unmarshal(raw, &quoted); err != nil {
			return nil //nolint:nilerr // an unreadable ID is an unusable row, not a bad file
		}
		id.value, _ = strconv.ParseInt(strings.TrimSpace(quoted), 10, 64)
		return nil
	}
	if n, err := strconv.ParseInt(text, 10, 64); err == nil {
		id.value = n
		return nil
	}
	if f, err := strconv.ParseFloat(text, 64); err == nil && f > 0 && f < 1<<53 {
		id.value = int64(f)
	}
	return nil
}

// fedBanText is a string; a value of any other kind reads as empty.
type fedBanText string

func (t *fedBanText) UnmarshalJSON(raw []byte) error {
	*t = ""
	if len(raw) == 0 || raw[0] != '"' {
		return nil
	}
	return json.Unmarshal(raw, (*string)(t))
}

func (row fedBanRow) ban() (models.FederationBan, bool) {
	id := row.UserID
	if !id.present {
		id = row.ID
	}
	if id.value <= 0 {
		return models.FederationBan{}, false
	}
	return models.FederationBan{UserID: id.value, Reason: string(row.Reason)}, true
}

// csvFormulaText reports whether a spreadsheet would read the cell as a formula once any
// quotes this export added are set aside: it starts, after white space, with = + - or @, or
// with a tab or a carriage return.
func csvFormulaText(cell string) bool {
	cell = strings.TrimLeft(cell, "'")
	if cell == "" {
		return false
	}
	if cell[0] == '\t' || cell[0] == '\r' {
		return true
	}
	cell = strings.TrimLeftFunc(cell, unicode.IsSpace)
	return cell != "" && strings.ContainsRune("=+-@", rune(cell[0]))
}

// escapeCSVText makes a text cell of an exported CSV file plain text for a spreadsheet, and
// unescapeCSVText takes exactly that quote off again.
func escapeCSVText(cell string) string {
	if csvFormulaText(cell) {
		return "'" + cell
	}
	return cell
}

func unescapeCSVText(cell string) string {
	if rest, ok := strings.CutPrefix(cell, "'"); ok && csvFormulaText(rest) {
		return rest
	}
	return cell
}

func formatFedBanCSV(bans []models.FederationBan, mini bool) ([]byte, error) {
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	if mini {
		_ = w.Write([]string{"id", "reason"})
		for _, ban := range bans {
			_ = w.Write([]string{strconv.FormatInt(ban.UserID, 10), escapeCSVText(ban.Reason)})
		}
	} else {
		_ = w.Write([]string{"id", "reason", "banned_by"})
		for _, ban := range bans {
			_ = w.Write([]string{
				strconv.FormatInt(ban.UserID, 10),
				escapeCSVText(ban.Reason),
				strconv.FormatInt(ban.BannedBy, 10),
			})
		}
	}
	w.Flush()
	return buf.Bytes(), w.Error()
}

func formatFedBanJSONL(bans []models.FederationBan) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	for _, ban := range bans {
		if err := enc.Encode(map[string]any{
			"user_id":   ban.UserID,
			"reason":    ban.Reason,
			"banned_by": ban.BannedBy,
		}); err != nil {
			return nil, err
		}
	}
	return buf.Bytes(), nil
}

// refuseTelegramFileRedirect stops a Telegram file download at its first redirect.
func refuseTelegramFileRedirect(*http.Request, []*http.Request) error {
	return http.ErrUseLastResponse
}

func downloadTelegramFile(b *gotgbot.Bot, fileID string) ([]byte, error) {
	if b == nil || fileID == "" {
		return nil, fmt.Errorf("missing file")
	}
	file, err := b.GetFile(fileID, &gotgbot.GetFileOpts{})
	if err != nil {
		return nil, err
	}
	// No error below wraps a URL error: the download URL holds the bot token (MAL-08).
	baseURL, err := url.Parse(backupDownloadBaseURL)
	if err != nil {
		return nil, fmt.Errorf("telegram file download: bad base URL")
	}
	downloadURL, err := url.Parse(fmt.Sprintf("%s%s/%s", backupDownloadBaseURL, b.Token, file.FilePath))
	if err != nil {
		return nil, fmt.Errorf("telegram file download: bad file path")
	}
	if downloadURL.Scheme != baseURL.Scheme || downloadURL.Host != baseURL.Host {
		return nil, fmt.Errorf("unexpected download host")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, downloadURL.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("telegram file download: build request")
	}
	// A redirect is never followed, whatever client is installed, so the token never goes to
	// another host; it is a failed download (its 3xx status is refused below).
	client := *backupDownloadHTTPClient
	client.CheckRedirect = refuseTelegramFileRedirect
	resp, err := client.Do(req)
	if err != nil {
		_, dlErr := telegramDownloadDoErr(ctx, err)
		return nil, dlErr
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("download status %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBackupFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxBackupFileSize {
		return nil, errTelegramFileTooLarge
	}
	return data, nil
}

func downloadFedBanDocument(b *gotgbot.Bot, doc *gotgbot.Document, tr *i18n.Translator) ([]byte, string) {
	fail, _ := tr.GetString("feds_import_failed")
	if doc.FileSize > maxFedBanFileSize {
		return nil, fail
	}
	data, err := downloadTelegramFile(b, doc.FileId)
	if err != nil {
		log.Errorf("[Federations] download: %v", err)
		return nil, fail
	}
	if len(data) > maxFedBanFileSize {
		return nil, fail
	}
	return data, ""
}
