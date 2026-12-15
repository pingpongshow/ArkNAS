package api

import (
	"net/http"

	"arrayinspect/internal/guest"
	"arrayinspect/internal/luks"
	"arrayinspect/internal/share"
)

// OpenGuest says how a drive is opened.
type OpenGuest struct {
	Write bool `json:"write"`
	Sure  bool `json:"sure,omitempty"` // somebody has read what could happen if it's changed
	// Key is for one that is encrypted.
	Key luks.Secret `json:"key,omitempty"`
}

// PrepareGuest erases a drive for backups.
type PrepareGuest struct {
	Serial string      `json:"serial"`
	Model  string      `json:"model"` // as somebody typed it, to agree
	Label  string      `json:"label"`
	Key    luks.Secret `json:"key,omitempty"` // then everything on it is encrypted
}

// GuestSettings are what is remembered about a drive.
type GuestSettings struct {
	Name  string    `json:"name"`  // the folder's, below /mnt/disks
	Auto  bool      `json:"auto"`  // it's opened as soon as it's plugged in
	Write bool      `json:"write"` // and may be changed then
	SMB   share.SMB `json:"smb"`
}

func guestRoutes() []Route {
	r := func(method, path, says string, in any, do func(*guest.Manager, http.ResponseWriter, *http.Request) error) Route {
		return route(method, path, says, in, guest.View{}, "", func(s *Server, w http.ResponseWriter, q *http.Request) (any, error) {
			if s.Guests == nil {
				return nil, invalid("there are no other drives here")
			}
			if err := do(s.Guests, w, q); err != nil {
				return nil, err
			}
			return s.Guests.View()
		})
	}
	named := func(do func(*guest.Manager, string) error, what string) func(*guest.Manager, http.ResponseWriter, *http.Request) error {
		return func(m *guest.Manager, _ http.ResponseWriter, q *http.Request) error { return do(m, q.PathValue(what)) }
	}
	return []Route{
		r("GET", "/guests", "Drives that belong neither to the array nor to a pool, such as USB disks.", nil, func(*guest.Manager, http.ResponseWriter, *http.Request) error { return nil }),
		r("PUT", "/guests/drives/{id}", "Changes the name of a drive's folder, whether it's opened by itself, and who may use it over the network.", GuestSettings{}, func(m *guest.Manager, w http.ResponseWriter, q *http.Request) error {
			var x GuestSettings
			if err := read(q, &x); err != nil {
				return err
			}
			return m.SetDrive(q.PathValue("id"), guest.Known{Name: x.Name, Auto: x.Auto, Write: x.Write, SMB: x.SMB})
		}),
		r("DELETE", "/guests/drives/{id}", "Forgets these settings. Nothing on the drive changes.", nil, named((*guest.Manager).Forget, "id")),
		r("POST", "/guests/drives/{id}/open", "Opens a drive below /mnt/disks. Unless \"write\" is given, nothing on it can be changed.", OpenGuest{}, func(m *guest.Manager, w http.ResponseWriter, q *http.Request) error {
			var x OpenGuest
			if err := read(q, &x); err != nil {
				return err
			}
			return m.Open(q.PathValue("id"), x.Write, x.Sure, x.Key)
		}),
		r("POST", "/guests/prepare", "Erases a drive that belongs to nothing, and makes it ready for backups.", PrepareGuest{}, func(m *guest.Manager, w http.ResponseWriter, q *http.Request) error {
			var x PrepareGuest
			if err := read(q, &x); err != nil {
				return err
			}
			defer x.Key.Wipe()
			return m.Prepare(x.Serial, x.Model, x.Label, x.Key)
		}),
		r("POST", "/guests/drives/{id}/close", "Closes a drive. Then it can be unplugged.", nil, named((*guest.Manager).Close, "id")),
	}
}
