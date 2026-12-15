// Package notify tells people what they should know: on the server's pages, and by the ways
// that they set up, such as email. A message that can't be sent is tried again for a day.
package notify

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"arrayinspect/internal/speech"
)

// Level says how bad something is.
type Level string

const (
	Note    Level = "note"
	Warning Level = "warning"
	Urgent  Level = "urgent"
)

var levels = []Level{Note, Warning, Urgent}

// AtLeast compares two of them.
func (l Level) AtLeast(o Level) bool { return slices.Index(levels, l) >= slices.Index(levels, o) }

// Sorts are what can be chosen for each way: messages by how bad something is, and some that
// people may want to have elsewhere, or not at all.
var Sorts = []string{"urgent", "warning", "note", "system", "plugins", "containers", "report"}

// sorts checks a list of them, and puts them in order.
func sorts(l []string) ([]string, error) {
	for _, s := range l {
		if !slices.Contains(Sorts, s) {
			return nil, fmt.Errorf("%q isn't a kind of message", s)
		}
	}
	return slices.DeleteFunc(slices.Clone(Sorts), func(s string) bool { return !slices.Contains(l, s) }), nil
}

// Way is one way to reach people.
type Way struct {
	Name  string   `toml:"name" json:"name"`
	Was   string   `toml:"-" json:"was,omitempty"` // its name until now, if it gets another one
	Kind  string   `toml:"kind" json:"kind"`       // one of Kinds
	On    bool     `toml:"on" json:"on"`
	Takes []string `toml:"takes" json:"takes"` // some of Sorts
	// Level is a shorter way to say the same: everything that is at least this bad.
	Level Level `toml:"level,omitempty" json:"level,omitempty"`
	// URL is the service's address, or for Discord and Slack the one they made for you.
	// Then it's a secret too.
	URL    string   `toml:"url,omitempty" json:"url,omitempty"`
	To     []string `toml:"to,omitempty" json:"to,omitempty"`         // addresses, a topic, a chat or a user key
	Secret string   `toml:"secret,omitempty" json:"secret,omitempty"` // a password or token. It's never shown again
	Has    bool     `toml:"-" json:"has_secret,omitempty"`            // there is one
	// For email only:
	Server string `toml:"server,omitempty" json:"server,omitempty"` // with its port, such as "smtp.example.org:465"
	Plain  bool   `toml:"plain,omitempty" json:"plain,omitempty"`   // without encryption
	User   string `toml:"user,omitempty" json:"user,omitempty"`
	From   string `toml:"from,omitempty" json:"from,omitempty"`
}

// Kinds are the services that are known.
var Kinds = []string{"email", "ntfy", "telegram", "discord", "slack", "pushover", "gotify", "bark", "prowl", "pushbullet", "join", "pushplus", "serverchan", "webhook"}

var (
	wayName = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N} ._-]{0,39}$`)
	topic   = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	token   = regexp.MustCompile(`^[\x21-\x7e]{1,512}$`)
	sendKey = regexp.MustCompile(`^(?:sctp(\d{1,12})t)?[A-Za-z0-9]+$`) // the number is in the address of newer ones
)

// secretURL says whether the address alone lets one send.
func (w Way) secretURL() bool { return w.Kind == "discord" || w.Kind == "slack" }

// target is what a secret is sent to. If it changes, the secret has to be given again.
func (w Way) target() string {
	return w.Kind + " " + w.URL + " " + w.Server + fmt.Sprint(w.Plain) + w.User
}

// Valid says what is wrong.
func (w Way) Valid() error {
	if !wayName.MatchString(w.Name) {
		return errors.New("a way needs a name of up to 40 letters and digits")
	}
	bad := func(f string, a ...any) error { return fmt.Errorf("%s: "+f, append([]any{w.Name}, a...)...) }
	if !slices.Contains(Kinds, w.Kind) {
		return bad("%q isn't known", w.Kind)
	}
	if _, err := sorts(w.Takes); err != nil || w.Takes == nil {
		return bad("say which messages it's for")
	}
	if w.Kind != "email" && w.Secret != "" && !token.MatchString(w.Secret) {
		return bad("that can't be a token")
	}
	if slices.Contains([]string{"ntfy", "gotify", "discord", "slack", "bark", "webhook"}, w.Kind) && (w.Kind != "bark" || w.URL != "") {
		u, err := url.Parse(w.URL)
		if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Host == "" || u.User != nil || u.Fragment != "" {
			return bad("give the address of the service, beginning with https://")
		}
		if w.secretURL() && (u.Scheme != "https" || len(u.Path) < 2) {
			return bad("give the whole address that %s made for you", w.Kind)
		}
	}
	one := func(what string) error {
		if len(w.To) != 1 || !token.MatchString(w.To[0]) {
			return bad("give %s", what)
		}
		return nil
	}
	switch w.Kind {
	case "email":
		if h, p, err := net.SplitHostPort(w.Server); err != nil || h == "" || p == "" {
			return bad("give the mail server with its port, such as smtp.example.org:465")
		}
		if _, err := mail.ParseAddress(w.From); err != nil {
			return bad("%q isn't an email address to send from", w.From)
		}
		if len(w.To) == 0 {
			return bad("give an email address to send to")
		}
		for _, t := range w.To {
			if _, err := mail.ParseAddress(t); err != nil {
				return bad("%q isn't an email address", t)
			}
		}
		if strings.ContainsAny(w.User+w.Secret, "\r\n\x00") {
			return bad("the name or password has signs that can't be in it")
		}
		if w.Plain && w.User != "" {
			return bad("a password is only sent with encryption")
		}
	case "ntfy":
		if len(w.To) != 1 || !topic.MatchString(w.To[0]) {
			return bad("give a topic of letters, digits, - and _")
		}
	case "gotify":
		if w.Secret == "" && !w.Has {
			return bad("give the token that Gotify made for an application")
		}
	case "bark", "prowl", "pushbullet", "join", "pushplus", "serverchan":
		if w.Secret == "" && !w.Has {
			return bad("give the key")
		}
		if w.Kind == "serverchan" && w.Secret != "" && !sendKey.MatchString(w.Secret) {
			return bad("that isn't a key of ServerChan")
		}
		if len(w.To) > 0 && (w.Kind != "join" || len(w.To) != 1 || !token.MatchString(w.To[0])) {
			return bad("that can't be a device")
		}
	case "telegram", "pushover":
		if w.Secret == "" && !w.Has {
			return bad("give the token")
		}
		return one(map[string]string{"telegram": "the number of the chat", "pushover": "your user key"}[w.Kind])
	}
	return nil
}

// Message is what is sent.
type Message struct {
	Server string    `json:"server"`
	Level  Level     `json:"level"`
	Title  string    `json:"title"`
	Text   string    `json:"text,omitempty"`
	Do     string    `json:"do,omitempty"` // what to do about it
	Over   bool      `json:"over"`         // it's in order again
	Sort   string    `json:"sort,omitempty"`
	Time   time.Time `json:"time"`
	lang   string
}

func (m Message) subject() string {
	s := map[Level]string{Urgent: "Urgent", Warning: "Warning"}[m.Level]
	if m.Over {
		s = "Solved"
	}
	if s != "" {
		s = speech.In(m.lang, s) + ": "
	}
	return s + m.Title
}

// in is the message in the language of the server's owner.
func (m Message) in(language string) Message {
	m.Title, m.Text, m.Do, m.lang = speech.In(language, m.Title), speech.In(language, m.Text), speech.In(language, m.Do), language
	return m
}

func (m Message) body() string {
	var l []string
	for _, s := range []string{m.Text, m.Do} {
		if s != "" {
			l = append(l, s)
		}
	}
	return strings.Join(l, "\n\n")
}

// never is for what another try can't mend.
type never struct{ error }

// client follows nothing to elsewhere, because the request may have a secret.
var client = &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// These have one address for everybody. Tests use another.
var (
	telegram, pushover = "https://api.telegram.org", "https://api.pushover.net"
	bark               = "https://api.day.app" // unless somebody has a server of their own
	prowl, pushbullet  = "https://api.prowl.app", "https://api.pushbullet.com"
	joins, pushplus    = "https://joinjoaomgcd.appspot.com", "https://www.pushplus.plus"
	serverchan         = func(number string) string { // newer keys have a server of their own
		if number != "" {
			return "https://" + number + ".push.ft07.com/send"
		}
		return "https://sctapi.ftqq.com"
	}
)

// answer is what some services say with a good number although they haven't taken a message.
type answer struct {
	Success       *bool  `json:"success"`
	Code          *int   `json:"code"`
	ErrorMessage  string `json:"errorMessage"`
	Msg           string `json:"msg"`
	Message       string `json:"message"`
	Notifications []struct {
		Status string `json:"status"`
		Error  string `json:"error"`
	} `json:"notifications"`
}

func (a answer) bad(kind string) string {
	switch kind {
	case "join":
		if a.Success != nil && !*a.Success {
			return or(a.ErrorMessage, "an error")
		}
	case "pushplus", "serverchan":
		if good := map[string]int{"pushplus": 200}[kind]; a.Code != nil && *a.Code != good {
			return or(a.Msg, or(a.Message, "an error"))
		}
	case "prowl":
		for _, n := range a.Notifications {
			if n.Status == "error" {
				return or(strings.ReplaceAll(n.Error, "_", " "), "an error")
			}
		}
	}
	return ""
}

// Send sends one message. An error never has a secret in it.
func (w Way) Send(ctx context.Context, m Message) error {
	post := func(to string, head map[string]string, body any) error {
		method, in := "GET", io.Reader(nil)
		if body != nil {
			b, err := json.Marshal(body)
			if err != nil {
				return err
			}
			method, in = "POST", bytes.NewReader(b)
		}
		q, err := http.NewRequestWithContext(ctx, method, to, in)
		if err != nil {
			return never{errors.New("the address can't be used")}
		}
		if body != nil {
			q.Header.Set("Content-Type", "application/json")
		}
		q.Header.Set("User-Agent", "ArkNAS")
		for k, v := range head {
			q.Header.Set(k, v)
		}
		r, err := client.Do(q)
		if err != nil {
			var u *url.Error // it says the whole address, which may be a secret
			if errors.As(err, &u) {
				err = u.Err
			}
			return fmt.Errorf("%s can't be reached: %w", q.URL.Hostname(), err)
		}
		defer r.Body.Close()
		said, _ := io.ReadAll(io.LimitReader(r.Body, 1<<16))
		switch {
		case r.StatusCode/100 == 2:
			var a answer
			if json.Unmarshal(said, &a) == nil {
				if why := a.bad(w.Kind); why != "" {
					if w.Secret != "" { // it may repeat what it was asked with
						why = strings.ReplaceAll(why, w.Secret, "…")
					}
					return never{fmt.Errorf("%s doesn't accept the message: %s", q.URL.Hostname(), cut(why, 200))}
				}
			}
			return nil
		case r.StatusCode == 429 || r.StatusCode/100 == 5:
			return fmt.Errorf("%s is busy or has a fault (%d)", q.URL.Hostname(), r.StatusCode)
		case r.StatusCode == 401 || r.StatusCode == 403:
			return never{fmt.Errorf("%s refuses the token (%d)", q.URL.Hostname(), r.StatusCode)}
		}
		return never{fmt.Errorf("%s doesn't accept the message (%d)", q.URL.Hostname(), r.StatusCode)}
	}
	base, title := strings.TrimRight(w.URL, "/"), m.Server+": "+m.subject()
	all := title
	if b := m.body(); b != "" {
		all += "\n" + b
	}
	nr := max(0, slices.Index(levels, m.Level))
	if m.Over {
		nr = 0
	}
	switch w.Kind {
	case "email":
		return w.mail(ctx, m)
	case "ntfy":
		h := map[string]string{}
		if w.Secret != "" {
			h["Authorization"] = "Bearer " + w.Secret
		}
		return post(base, h, map[string]any{"topic": w.To[0], "title": title, "message": or(m.body(), title), "priority": []int{3, 4, 5}[nr]})
	case "gotify":
		return post(base+"/message", map[string]string{"X-Gotify-Key": w.Secret}, map[string]any{"title": title, "message": or(m.body(), title), "priority": []int{3, 6, 9}[nr]})
	case "discord": // nobody is mentioned, whatever the text has in it
		return post(w.URL, nil, map[string]any{"content": cut(all, 1900), "allowed_mentions": map[string]any{"parse": []string{}}})
	case "slack":
		return post(w.URL, nil, map[string]any{"text": strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(cut(all, 3000))})
	case "telegram":
		return post(telegram+"/bot"+url.PathEscape(w.Secret)+"/sendMessage", nil, map[string]any{"chat_id": w.To[0], "text": cut(all, 4000), "disable_notification": nr == 0})
	case "pushover":
		return post(pushover+"/1/messages.json", nil, map[string]any{"token": w.Secret, "user": w.To[0], "title": cut(title, 240), "message": cut(or(m.body(), title), 1000), "priority": []int{-1, 0, 1}[nr]})
	case "bark":
		return post(or(base, bark)+"/push", nil, map[string]any{"device_key": w.Secret, "title": title, "body": or(m.body(), title), "group": m.Server, "level": []string{"passive", "active", "timeSensitive"}[nr]})
	case "prowl":
		return post(prowl+"/2/add", nil, map[string]any{"apikeys": []string{w.Secret}, "application": cut(m.Server, 60), "event": cut(m.subject(), 250), "description": cut(m.body(), 2500), "priority": []string{"moderate", "normal", "high"}[nr]})
	case "pushbullet":
		return post(pushbullet+"/v2/pushes", map[string]string{"Access-Token": w.Secret}, map[string]any{"type": "note", "title": title, "body": m.body()})
	case "join": // it only takes an address with everything in it
		to := "group.all"
		if len(w.To) > 0 {
			to = w.To[0]
		}
		return post(joins+"/_ah/api/messaging/v1/sendPush?"+url.Values{"apikey": {w.Secret}, "deviceId": {to}, "title": {cut(title, 200)}, "text": {cut(or(m.body(), title), 1000)}}.Encode(), nil, nil)
	case "pushplus":
		return post(pushplus+"/send", nil, map[string]any{"token": w.Secret, "title": cut(title, 90), "content": or(m.body(), title), "template": "txt"})
	case "serverchan":
		number := ""
		if x := sendKey.FindStringSubmatch(w.Secret); x != nil {
			number = x[1]
		}
		return post(serverchan(number)+"/"+url.PathEscape(w.Secret)+".send", nil, map[string]any{"title": cut(strings.Join(strings.Fields(title), " "), 32), "desp": all})
	case "webhook":
		h := map[string]string{}
		if w.Secret != "" {
			h["Authorization"] = "Bearer " + w.Secret
		}
		return post(w.URL, h, m)
	}
	return never{fmt.Errorf("%q isn't known", w.Kind)}
}

// Chat is one that a Telegram bot has heard of.
type Chat struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// Chats finds those that somebody has written to this bot from in the last day, the newest first.
func (w Way) Chats(ctx context.Context) ([]Chat, error) {
	q, err := http.NewRequestWithContext(ctx, "GET", telegram+"/bot"+url.PathEscape(w.Secret)+"/getUpdates", nil)
	if err != nil {
		return nil, errors.New("that can't be a token")
	}
	r, err := client.Do(q)
	if err != nil {
		var u *url.Error // it says the whole address, with the token
		if errors.As(err, &u) {
			err = u.Err
		}
		return nil, fmt.Errorf("Telegram can't be reached: %w", err)
	}
	defer r.Body.Close()
	if r.StatusCode == 401 || r.StatusCode == 404 {
		return nil, errors.New("Telegram doesn't know this token")
	}
	type chat struct {
		ID    int64  `json:"id"`
		Title string `json:"title"`
		First string `json:"first_name"`
		Last  string `json:"last_name"`
		User  string `json:"username"`
	}
	type in struct{ Chat chat }
	var x struct {
		Result []struct {
			Message     *in `json:"message"`
			ChannelPost *in `json:"channel_post"`
			Member      *in `json:"my_chat_member"`
		} `json:"result"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&x); err != nil || r.StatusCode != 200 {
		return nil, fmt.Errorf("Telegram's answer can't be read (%d)", r.StatusCode)
	}
	out := []Chat{}
	for _, u := range slices.Backward(x.Result) {
		for _, m := range []*in{u.Message, u.ChannelPost, u.Member} {
			if m == nil || m.Chat.ID == 0 {
				continue
			}
			c := Chat{ID: fmt.Sprint(m.Chat.ID), Name: or(m.Chat.Title, or(strings.TrimSpace(m.Chat.First+" "+m.Chat.Last), m.Chat.User))}
			if !slices.ContainsFunc(out, func(o Chat) bool { return o.ID == c.ID }) {
				out = append(out, c)
			}
		}
	}
	return out, nil
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func cut(s string, most int) string {
	if r := []rune(s); len(r) > most {
		return string(r[:most-1]) + "…"
	}
	return s
}

// login is an old way to sign in that some mail servers still insist on.
type login struct{ user, pass string }

func (l login) Start(s *smtp.ServerInfo) (string, []byte, error) {
	if !s.TLS {
		return "", nil, errors.New("the connection isn't encrypted")
	}
	return "LOGIN", nil, nil
}

// asked answers LOGIN's two questions in turn.
type asked struct {
	login
	n int
}

func (a *asked) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	a.n++
	switch a.n {
	case 1:
		return []byte(a.user), nil
	case 2:
		return []byte(a.pass), nil
	}
	return nil, errors.New("the mail server asks for something else")
}

// roots are the authorities to trust. Tests have their own.
var roots = &tls.Config{MinVersion: tls.VersionTLS12}

func (w Way) mail(ctx context.Context, m Message) error {
	host, port, err := net.SplitHostPort(w.Server)
	if err != nil {
		return never{err}
	}
	ctx, done := context.WithTimeout(ctx, time.Minute)
	defer done()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", w.Server)
	if err != nil {
		return fmt.Errorf("the mail server can't be reached: %w", err)
	}
	defer conn.Close()
	t, _ := ctx.Deadline()
	conn.SetDeadline(t)
	conf := roots.Clone()
	conf.ServerName = host
	if port == "465" && !w.Plain {
		conn = tls.Client(conn, conf)
	}
	c, err := smtp.NewClient(conn, host)
	if err != nil {
		return fmt.Errorf("the mail server doesn't answer as it should: %w", err)
	}
	defer c.Close()
	if port != "465" && !w.Plain {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return never{errors.New("the mail server has no encryption on this port")}
		}
		if err := c.StartTLS(conf); err != nil {
			return fmt.Errorf("the mail server's encryption can't be used: %w", err)
		}
	}
	if w.User != "" {
		var a smtp.Auth = smtp.PlainAuth("", w.User, w.Secret, host)
		if _, how := c.Extension("AUTH"); !strings.Contains(" "+how+" ", " PLAIN ") && strings.Contains(" "+how+" ", " LOGIN ") {
			a = &asked{login: login{w.User, w.Secret}}
		}
		if err := c.Auth(a); err != nil {
			return never{errors.New("the mail server refuses the name or password")}
		}
	}
	from, err := mail.ParseAddress(w.From)
	if err != nil {
		return never{err}
	}
	if err := c.Mail(from.Address); err != nil {
		return fmt.Errorf("the mail server doesn't accept the sender: %w", err)
	}
	var to []string
	for _, a := range w.To {
		x, err := mail.ParseAddress(a)
		if err != nil {
			return never{err}
		}
		if err := c.Rcpt(x.Address); err != nil {
			return fmt.Errorf("the mail server doesn't accept %s: %w", x.Address, err)
		}
		to = append(to, x.String())
	}
	d, err := c.Data()
	if err != nil {
		return err
	}
	id := make([]byte, 12)
	rand.Read(id)
	_, domain, _ := strings.Cut(from.Address, "@")
	line := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	fmt.Fprintf(d, "From: %s\r\nTo: %s\r\nSubject: %s\r\nDate: %s\r\nMessage-ID: <%s@%s>\r\nAuto-Submitted: auto-generated\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n",
		from, strings.Join(to, ", "), mime.QEncoding.Encode("utf-8", line(m.Server+": "+m.subject())), m.Time.Format(time.RFC1123Z), hex.EncodeToString(id), domain)
	q := quotedprintable.NewWriter(d)
	io.WriteString(q, strings.ReplaceAll(or(m.body(), m.subject())+"\n\n"+m.Server+", "+m.Time.Format(map[bool]string{true: "2 January 2006, 15:04", false: "2006-01-02, 15:04"}[m.lang == "" || m.lang == "en"])+"\n", "\n", "\r\n"))
	if err := errors.Join(q.Close(), d.Close()); err != nil {
		return fmt.Errorf("the mail server doesn't accept the message: %w", err)
	}
	c.Quit()
	return nil
}
