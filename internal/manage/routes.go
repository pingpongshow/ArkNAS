package manage

import (
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"rsc.io/qr"

	"arrayinspect/internal/about"
	"arrayinspect/internal/access"
	"arrayinspect/internal/api"
	"arrayinspect/internal/clock"
	"arrayinspect/internal/outgoing"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/users"
)

// Me says who is asking, and what they need to do first.
type Me struct {
	Server string `json:"server"` // its name
	Setup  bool   `json:"setup"`  // there is no administrator yet
	// Forgotten means that a new password can be chosen with the code on the server's own screen.
	Forgotten bool     `json:"forgotten,omitempty"`
	User      string   `json:"user,omitempty"`
	Role      string   `json:"role,omitempty"`
	Second    bool     `json:"second,omitempty"` // has a second factor
	Can       []string `json:"can"`              // such as "storage:change"
	// Terminal means that they may open a command line.
	Terminal bool `json:"terminal,omitempty"`
	// Version is only told to those who are signed in.
	Version string `json:"version,omitempty"`
	Says    string `json:"description,omitempty"` // what the owner wrote about the server
	// Safe means that the server was started without plugins, packages, containers and machines.
	Safe bool `json:"safe,omitempty"`
	// Tailscale means that its package is installed, or that it should be.
	Tailscale bool `json:"tailscale,omitempty"`
	// Picture changes with one's own picture. It's empty if there is none.
	Picture string `json:"picture,omitempty"`
}

// First makes the first administrator.
type First struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Terms    int    `json:"terms,omitempty"` // the number of the text under "Terms and warnings" that was confirmed
}

// Login is for signing in.
type Login struct {
	Name     string `json:"name"`
	Password string `json:"password"`
	Code     string `json:"code,omitempty"` // from an authenticator app
}

// NewPassword is for changing one's own.
type NewPassword struct {
	Old string `json:"old"`
	New string `json:"new"`
}

// Password proves that the owner is still at the computer.
type Password struct {
	Password string `json:"password"`
}

// Factor is the beginning of a second factor.
type Factor struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
	// Picture is the same as a square code, as the path of an SVG image of PictureSize squares.
	Picture     string `json:"picture"`
	PictureSize int    `json:"picture_size"`
}

// Proof shows that the app has the secret.
type Proof struct {
	Password string `json:"password"`
	Secret   string `json:"secret"`
	Code     string `json:"code"`
}

// Codes work once each, if the phone is lost.
type Codes struct {
	Recovery []string `json:"recovery"`
}

// TokenWish describes a new token.
type TokenWish struct {
	Password string   `json:"password"`
	Name     string   `json:"name"`
	Says     string   `json:"description,omitempty"`
	Can      []string `json:"can"`                // such as "storage:read"
	Days     int      `json:"days"`               // until it ends
	Keep     bool     `json:"keep_end,omitempty"` // when changing one: it ends when it did before
}

// NewToken is shown once.
type NewToken struct {
	access.Token
	Text string `json:"text"`
}

// ServerName is a new name.
type ServerName struct {
	Name string `json:"name"`
}

// Restart says how.
type Restart struct {
	Safe bool `json:"safe,omitempty"` // once without plugins, packages, containers, machines and scripts
}

// Routes is what this service answers itself.
var Routes []Route

func init() {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, do}
	}
	read := func(g string) Right { return Right{Group: g} }
	change := func(g string) Right { return Right{Group: g, Change: true} }
	Routes = append(append(append(append(append(append(confRoutes(), assistantRoutes()...), dockerRoutes()...), vmRoutes()...), append(networkRoutes(), noticeRoutes()...)...), append(append(takeoverRoutes(), append(scriptRoutes(), pythonRoutes()...)...), append(append(upsRoutes(), append(vpnRoutes(), append(ddnsRoutes(), append(append(historyRoutes(), systemRoutes()...), append(driveHistRoutes(), append(publicRoutes(), widgetRoutes()...)...)...)...)...)...), append(append(firewallRoutes(), tailnetRoutes()...), append(append(themeRoutes(), accessRoutes()...), append(homeRoutes(), append(updateRoutes(), append(append(nameRoutes(), runRoutes()...), append(storeRoutes(), append(append(fileRoutes(), chooseRoutes()...), append(append(toolRoutes(), moreRoutes()...), append(bootRoutes(), append(startRoutes(), append(append(appsaveRoutes(), backupRoutes()...), append(machineRoutes(), append(append(pluginRoutes(), packageRoutes()...), append(faceRoutes(), trialRoutes()...)...)...)...)...)...)...)...)...)...)...)...)...)...)...)...)...), []Route{
		r("GET", "/auth", "Who is asking, and what they may do. It's also answered for those who aren't signed in.", Open, nil, Me{}, (*Server).me),
		r("POST", "/auth/setup", "Makes the first administrator of a new server.", Open, First{}, Me{}, (*Server).first),
		r("POST", "/auth/forgotten", "Gives an administrator a new password. It needs the code that the server shows on its own screen after \"forgotten password\" was chosen in the menu at its start.", Open, Forgotten{}, Me{}, (*Server).forgotten),
		r("POST", "/auth/login", "Signs in. The answer sets a cookie.", Open, Login{}, Me{}, (*Server).login),
		r("POST", "/auth/logout", "Signs out.", Own, nil, Me{}, (*Server).logout),
		r("PUT", "/auth/password", "Changes one's own password. All one's other sessions end.", Own, NewPassword{}, Me{}, (*Server).password),
		r("GET", "/auth/sessions", "One's own sessions, or for an administrator everybody's.", Own, nil, []access.Session{}, (*Server).sessions),
		r("DELETE", "/auth/sessions/{id}", "Ends a session.", Own, nil, []access.Session{}, (*Server).endSession),
		r("POST", "/auth/second", "Begins to set up an authenticator app.", Own, nil, Factor{}, (*Server).beginSecond),
		r("PUT", "/auth/second", "Ends setting it up, with a code from the app. From then on, signing in needs a code too.", Own, Proof{}, Codes{}, (*Server).finishSecond),
		r("POST", "/auth/second/remove", "Signing in doesn't need a code any more.", Own, Password{}, Me{}, (*Server).removeSecond),
		r("DELETE", "/auth/second/{user}", "Removes somebody's second factor, for example because their phone is lost.", Right{Person: true, Admin: true}, nil, Me{}, (*Server).dropSecond),
		r("GET", "/auth/tokens", "Keys for programs. Nobody sees their text again.", Own, nil, []access.Token{}, (*Server).tokens),
		r("POST", "/auth/tokens", "Makes a key for a program.", Own, TokenWish{}, NewToken{}, (*Server).newToken),
		r("PUT", "/auth/tokens/{id}", "Changes what a key is called, what it may do and when it ends. Its text stays the same. One's own password is only needed if it could do more than before.", Own, TokenWish{}, []access.Token{}, (*Server).changeToken),
		r("GET", "/auth/programs", "How programs use the server: whether they may, how much they asked today, and what was refused.", Own, nil, Programs{}, (*Server).seePrograms),
		r("PUT", "/auth/programs", "Lets programs with a key in, or no more. The keys stay.", Right{Person: true, Admin: true}, ProgramsOn{}, Programs{}, (*Server).setPrograms),
		r("DELETE", "/auth/tokens/{id}", "Ends a key.", Own, nil, []access.Token{}, (*Server).dropToken),
		r("GET", "/system", "The server, its parts and how it does.", read("system"), nil, System{}, (*Server).system),
		r("GET", "/system/about", "What the computer is made of, as far as it tells. Only administrators who are signed in see the board's serial number.", read("system"), nil, about.Info{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, w access.Who) (any, error) {
			x := s.Host.About()
			if !w.Local && (w.Role != users.Admin || w.Token != "") {
				x.Board.Serial = ""
			}
			return x, nil
		}),
		r("GET", "/drives/traffic", "What was read from each drive and written to it since the server started. It wakes none.", read("storage"), nil, []Traffic{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Host.Traffic(), nil
		}),
		r("GET", "/schedules", "Everything that the server does by a plan, of whatever kind, with the next and the last time. Scripts and backups are only listed for administrators. It wakes no disk.", read("system"), nil, []api.Planned{}, (*Server).schedules),
		r("GET", "/system/going", "What would be cut off if the server stopped now: files that are open on other computers, work, scripts and machines. It wakes no disk. Only administrators see names of files.", read("system"), nil, Going{}, (*Server).going),
		r("PUT", "/system/name", "Gives the server another name in the network.", change("system"), ServerName{}, System{}, (*Server).rename),
		r("POST", "/system/restart", "Restarts the server. Storage is stopped first. With \"safe\", the next start is without plugins, added packages, and containers, machines or scripts that start by themselves.", change("system"), Restart{}, nil, (*Server).restart),
		r("POST", "/system/shutdown", "Switches the server off. Storage is stopped first.", change("system"), nil, nil, (*Server).shutdown),
		r("GET", "/system/settings", "The ports of the pages, how long a sign-in lasts, and the clock.", read("settings"), nil, Machine{}, (*Server).settings),
		r("PUT", "/system/settings", "Changes these. What isn't given stays as it was. After another port for https://, the pages are only there, and the old port comes back after two minutes if nobody confirms the new one with /network/keep and the key in \"trial\".", change("settings"), Machine{}, Machine{}, (*Server).setSettings),
		r("GET", "/system/power", "How fast the processor runs, and which ways to save power it has.", read("system"), nil, Clocks{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Host.Clocks(), nil
		}),
		r("GET", "/network/sharing", "Whether the services that offer shares over SMB and NFS run, and which computers are connected now. It asks no disk.", Right{Group: "shares"}, nil, Sharing{}, (*Server).sharing),
		r("GET", "/network/smb-extra", "Lines that the owner added to Samba's settings.", Right{Group: "network", Admin: true}, nil, Extra{}, (*Server).seeExtra),
		r("PUT", "/network/smb-extra", "Changes these lines. A text that Samba doesn't understand is refused.", commander, Extra{}, Extra{}, (*Server).setExtra),
		r("GET", "/system/clock", "How the server's clock is: its time, whether a time server has set it, and how far it's off.", read("settings"), nil, clock.Seen{}, (*Server).clock),
		r("PUT", "/system/clock", "Sets the clock. Only if it's set by hand.", change("settings"), ClockSet{}, clock.Seen{}, (*Server).setClock),
		r("POST", "/system/clock/try", "Asks one time server for its time, and changes nothing.", change("settings"), ClockTry{}, clock.Tried{}, (*Server).tryClock),
		r("GET", "/system/zones", "The time zones to choose from.", read("settings"), nil, []string{}, (*Server).zones),
		r("DELETE", "/system/commands", "Forgets the commands that were typed in terminals and kept.", Right{Group: "system", Change: true, Admin: true, Person: true}, nil, nil, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			if err := os.Remove(filepath.Join(s.Config, commands)); err != nil && !os.IsNotExist(err) {
				return nil, err
			}
			return nil, s.Persist()
		}),
		r("GET", "/system/keyboards", "The keyboards to choose from, for the server's own screen.", read("settings"), nil, []Keyboard{}, func(*Server, http.ResponseWriter, *http.Request, access.Who) (any, error) {
			return Keyboards(), nil
		}),
		r("GET", "/system/proxy", "The proxy through which the server reaches the internet.", Right{Group: "settings", Person: true, Admin: true}, nil, outgoing.Config{}, func(s *Server, _ http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
			return s.Outgoing.See(), nil
		}),
		r("PUT", "/system/proxy", "Changes it. Docker, Tailscale and scripts use it when they start again.", commander, outgoing.Config{}, outgoing.Config{}, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			var x outgoing.Config
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if err := s.Outgoing.Set(x); err != nil {
				return nil, refuse(err)
			}
			http.DefaultTransport.(*http.Transport).CloseIdleConnections()
			return s.Outgoing.See(), nil
		}),
		r("PUT", "/system/certificate", "Uses the owner's certificate for the pages, or the server's own again if both parts are empty.", Right{Group: "settings", Change: true, Person: true, Admin: true}, Pair{}, CertSeen{}, (*Server).setCert),
		r("GET", "/system/certificate", "Which certificate the pages use.", read("settings"), nil, CertSeen{}, (*Server).seeCert),
		r("POST", "/system/backup", "A copy of all settings, also of passwords. It has no files of the shares.", Right{Group: "settings", Change: true, Person: true, Admin: true}, BackupWish{}, nil, (*Server).backup),
		r("POST", "/system/restore", "Says what a backup of settings would change. With \"take\" it's used, and the server restarts.", Right{Group: "settings", Change: true, Person: true, Admin: true}, Restoring{}, Restored{}, (*Server).restore),
		r("GET", "/openapi.json", "This description.", read("system"), nil, nil, (*Server).openapi),
	}...)
	for i := range Routes {
		Routes[i].do = trialGuard(Routes[i].Method, Routes[i].Path, Routes[i].do)
	}
}

func (s *Server) openapi(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	return OpenAPI(), nil
}

func (s *Server) about(w access.Who) (Me, error) {
	m := Me{Server: s.Host.Name(), Can: []string{}}
	if w.Name == "" {
		var err error
		m.Setup, err = s.Setup.Needed()
		m.Forgotten = !m.Setup && s.Way.Open(time.Now())
		return m, err
	}
	if x, err := s.Book.Load(); err == nil {
		m.Says = x.Says
	}
	m.Safe, m.Picture = s.IsSafe, s.faces().Stamp(w.Number)
	m.Tailscale = s.Tailnet != nil && (s.Tailnet.On() || s.Tailnet.Host.Here())
	m.User, m.Role, m.Second, m.Version = w.Name, w.Role, s.Keeper.Second(w.Number), s.Version
	for _, g := range access.Groups {
		if w.May(g, true) {
			m.Can = append(m.Can, g+":change")
		} else if w.May(g, false) {
			m.Can = append(m.Can, g+":read")
		}
	}
	if w.Role == users.Admin && w.Token == "" {
		x, _ := s.Book.Load()
		m.Terminal = x.Terminal
	}
	return m, nil
}

func (s *Server) me(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	w, err := s.who(q)
	if err != nil {
		w = access.Who{}
	}
	return s.about(w)
}

func client(q *http.Request) string { return q.Header.Get(ClientHeader) }

func (s *Server) first(w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	var x First
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if need, err := s.Setup.Needed(); err != nil {
		return nil, err
	} else if !need {
		return nil, rest.Fail(http.StatusConflict, "refused", "this server has an administrator already")
	}
	if x.Password == "" {
		return nil, rest.Invalid("choose a password")
	}
	if x.Terms != 0 && x.Terms != TermsNow {
		return nil, rest.Invalid("the terms and warnings have changed. Load this page again")
	}
	var p api.People
	if err := s.api.Do("PUT", "/users/"+escape(x.Name), api.Person{Password: x.Password, Role: users.Admin}, &p); err != nil {
		return nil, from(err)
	}
	if x.Terms != 0 {
		if err := s.agree(x.Terms, x.Name); err != nil { // a notice asks for it again
			log.Printf("terms: %v", err)
		}
	}
	s.Setup.Tick()
	if err := s.offerAssistant(); err != nil {
		log.Printf("the setup assistant won't be offered: %v", err)
	}
	return s.enter(w, q, Login{Name: x.Name, Password: x.Password})
}

// from keeps what the storage daemon said about a wrong request.
func from(err error) error {
	if f, ok := err.(api.Failed); ok {
		status := http.StatusConflict
		if f.Code == "invalid" {
			status = http.StatusBadRequest
		}
		return rest.With(status, f.Code, err)
	}
	return rest.With(http.StatusBadGateway, "failed", err)
}

func (s *Server) login(w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	if err := own(q); err != nil && q.Header.Get("Origin") != "" { // signing someone in as somebody else
		return nil, err
	}
	var x Login
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	return s.enter(w, q, x)
}

func (s *Server) enter(w http.ResponseWriter, q *http.Request, x Login) (any, error) {
	text, who, err := s.Keeper.SignIn(access.Trial{Name: x.Name, Password: x.Password, Code: x.Code, From: client(q), With: q.UserAgent()})
	if err != nil {
		return nil, err
	}
	name, safe := cookie(q)
	// It's kept when the browser is closed, as phones close it often. The server ends the
	// session itself, after the time under Management access without use.
	http.SetCookie(w, &http.Cookie{Name: name, Value: text, Path: "/", Secure: safe, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: int(access.Longest / time.Second)})
	s.SignIns.Add(SignIn{Time: time.Now(), User: who.Name, From: client(q)})
	return s.about(who)
}

func (s *Server) logout(w http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	if who.Session != "" {
		s.Keeper.End(who, who.Session)
	}
	name, safe := cookie(q)
	http.SetCookie(w, &http.Cookie{Name: name, Path: "/", Secure: safe, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	return s.about(access.Who{})
}

func (s *Server) password(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x NewPassword
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if who.Local {
		return nil, rest.Invalid("use \"arknas user password NAME\" here")
	}
	if err := s.Keeper.Again(who, x.Old, client(q)); err != nil {
		return nil, err
	}
	if x.New == "" {
		return nil, rest.Invalid("choose a password")
	}
	var p api.People
	if err := s.api.Do("PUT", "/users/"+escape(who.Name), api.Person{Password: x.New}, &p); err != nil {
		return nil, from(err)
	}
	s.Keeper.Renew(who)
	return s.about(who)
}

func (s *Server) sessions(_ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
	return s.Keeper.Sessions(who), nil
}

func (s *Server) endSession(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	if err := s.Keeper.End(who, q.PathValue("id")); err != nil {
		return nil, err
	}
	return s.Keeper.Sessions(who), nil
}

func person(who access.Who) error {
	if who.Local {
		return rest.Invalid("root on the server itself has no account")
	}
	return nil
}

func (s *Server) beginSecond(_ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
	if err := person(who); err != nil {
		return nil, err
	}
	secret, uri := s.Keeper.Begin(who, s.Host.Name())
	p, size, err := square(uri)
	if err != nil {
		return nil, err
	}
	return Factor{secret, uri, p, size}, nil
}

// square makes a square code, as the path of an SVG.
func square(text string) (string, int, error) {
	c, err := qr.Encode(text, qr.M)
	if err != nil {
		return "", 0, err
	}
	var b strings.Builder
	for y := range c.Size {
		for x := range c.Size {
			if c.Black(x, y) {
				fmt.Fprintf(&b, "M%d %dh1v1h-1z", x, y)
			}
		}
	}
	return b.String(), c.Size, nil
}

func (s *Server) finishSecond(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x Proof
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if err := person(who); err != nil {
		return nil, err
	}
	if err := s.Keeper.Again(who, x.Password, client(q)); err != nil {
		return nil, err
	}
	codes, err := s.Keeper.Finish(who, x.Secret, x.Code)
	if err != nil {
		return nil, err
	}
	return Codes{codes}, nil
}

func (s *Server) removeSecond(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	var x Password
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if err := s.Keeper.Again(who, x.Password, client(q)); err != nil {
		return nil, err
	}
	if err := s.Keeper.Without(who.Number); err != nil {
		return nil, err
	}
	return s.about(who)
}

func (s *Server) dropSecond(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	m, err := s.Keeper.People()
	if err != nil {
		return nil, err
	}
	u, _, ok := m.Person(q.PathValue("user"))
	if !ok {
		return nil, rest.Fail(http.StatusNotFound, "unknown", "there is no user %s", q.PathValue("user"))
	}
	if u.Number == who.Number && !who.Local {
		return nil, rest.Invalid("remove your own with your password")
	}
	if err := s.Keeper.Without(u.Number); err != nil {
		return nil, err
	}
	return s.about(who)
}

func (s *Server) tokens(_ http.ResponseWriter, _ *http.Request, who access.Who) (any, error) {
	return s.Keeper.Tokens(who)
}

func (s *Server) dropToken(_ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
	if err := s.Keeper.DropToken(who, q.PathValue("id")); err != nil {
		return nil, err
	}
	return s.Keeper.Tokens(who)
}

func (s *Server) system(http.ResponseWriter, *http.Request, access.Who) (any, error) {
	return s.Host.System(s.Version)
}

func (s *Server) rename(_ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	var x ServerName
	if err := rest.Read(q, &x); err != nil {
		return nil, err
	}
	if err := validName(x.Name); err != nil {
		return nil, err
	}
	if err := s.Host.Rename(strings.ToLower(x.Name)); err != nil {
		return nil, err
	}
	return s.Host.System(s.Version)
}

func (s *Server) restart(w http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
	var x Restart
	if q.ContentLength != 0 {
		if err := rest.Read(q, &x); err != nil {
			return nil, err
		}
	}
	if err := s.busy(); err != nil {
		return nil, err
	}
	if err := s.Safe.Ask(x.Safe, s.Start); err != nil {
		return nil, err
	}
	out, err := s.power(w, "reboot")
	if err != nil && x.Safe {
		err = errors.Join(err, s.Safe.Ask(false, s.Start))
	}
	return out, err
}

func (s *Server) shutdown(w http.ResponseWriter, _ *http.Request, _ access.Who) (any, error) {
	return s.power(w, "poweroff")
}

// busy refuses to switch off in the middle of a change. It would be waited for, but nobody
// would know why the server doesn't go off.
func (s *Server) busy() error {
	var a api.Array
	if err := s.api.Do("GET", "/array", nil, &a); err == nil && a.Busy {
		return rest.Fail(http.StatusConflict, "busy", "storage is being changed right now. Wait until that's done")
	}
	return nil
}

func (s *Server) power(w http.ResponseWriter, what string) (any, error) {
	if err := s.busy(); err != nil {
		return nil, err
	}
	if err := s.Host.Power(what); err != nil {
		return nil, err
	}
	w.WriteHeader(http.StatusAccepted)
	return nil, nil
}
