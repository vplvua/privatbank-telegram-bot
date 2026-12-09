package telegram

import (
	"strconv"
	"strings"
	"time"
	_ "time/tzdata" // embed tz database: the runtime image has no zoneinfo

	"github.com/vplvua/privatbank-telegram-bot/internal/privatbank"
)

// nbsp is the thousands separator produced by JS toLocaleString('uk-UA').
const nbsp = " "

var kyiv = mustLoadLocation("Europe/Kyiv")

func mustLoadLocation(name string) *time.Location {
	loc, err := time.LoadLocation(name)
	if err != nil {
		panic(err)
	}
	return loc
}

// EscapeHTML escapes the characters Telegram's HTML parse mode requires
// to be escaped in text: &, < and >.
func EscapeHTML(s string) string {
	return htmlEscaper.Replace(s)
}

var htmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")

// FormatAmount formats a PrivatBank SUM string the way JS
// toLocaleString('uk-UA', {minimumFractionDigits: 2, maximumFractionDigits: 2})
// does: NBSP thousands separator, comma decimal separator, two decimals.
// An unparsable value is returned unchanged.
func FormatAmount(sum string) string {
	f, err := strconv.ParseFloat(strings.TrimSpace(sum), 64)
	if err != nil {
		return sum
	}
	s := strconv.FormatFloat(f, 'f', 2, 64)
	sign := ""
	if strings.HasPrefix(s, "-") {
		sign, s = "-", s[1:]
	}
	if s == "0.00" {
		sign = ""
	}
	intPart, frac, _ := strings.Cut(s, ".")

	var b strings.Builder
	for i, r := range intPart {
		if i > 0 && (len(intPart)-i)%3 == 0 {
			b.WriteString(nbsp)
		}
		b.WriteRune(r)
	}
	return sign + b.String() + "," + frac
}

// FormatDateTime trims the trailing seconds ":00" from "02.04.2026 14:32:00".
func FormatDateTime(s string) string {
	return strings.TrimSuffix(s, ":00")
}

// FormatTransaction renders a transaction notification in Telegram HTML.
// All bank-provided text is HTML-escaped.
func FormatTransaction(t privatbank.Transaction) string {
	icon, kind, sign := "🔴", "Списання", "-"
	if t.TRANTYPE == "C" {
		icon, kind, sign = "🟢", "Надходження", "+"
	}
	lines := []string{
		icon + " <b>" + kind + "</b>",
		sign + EscapeHTML(FormatAmount(t.SUM)) + " " + EscapeHTML(t.CCY),
		EscapeHTML(t.AUT_CNTR_NAM),
		EscapeHTML(t.OSND),
		EscapeHTML(FormatDateTime(t.DATE_TIME_DAT_OD_TIM_P)),
	}
	return strings.Join(lines, "\n")
}

// FormatKyivTime formats t like JS toLocaleString('uk-UA') with
// day/month/year/hour/minute in Europe/Kyiv: "09.12.2026, 12:05".
func FormatKyivTime(t time.Time) string {
	return t.In(kyiv).Format("02.01.2006, 15:04")
}

// FormatHeartbeat renders the daily "bot alive" message.
// notified is the number of transaction notifications sent since the
// previous heartbeat.
func FormatHeartbeat(checkedAt time.Time, notified int) string {
	lines := []string{
		"💚 <b>Бот працює</b>",
		"Остання перевірка: " + FormatKyivTime(checkedAt),
		"Сповіщень з останнього heartbeat: " + strconv.Itoa(notified),
	}
	return strings.Join(lines, "\n")
}

// StripHTML converts a message produced by this package to plain text for
// the parse-mode-free fallback: removes <b> tags and unescapes entities.
func StripHTML(s string) string {
	return htmlStripper.Replace(s)
}

var htmlStripper = strings.NewReplacer("<b>", "", "</b>", "", "&lt;", "<", "&gt;", ">", "&amp;", "&")
