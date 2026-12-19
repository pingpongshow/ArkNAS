package manage

import (
	"errors"
	"net/http"
	"time"

	"arrayinspect/internal/access"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/zfs"
)

// ZFSView is all datasets, and what can be chosen for them.
type ZFSView struct {
	Datasets     []zfs.Dataset `json:"datasets"`
	Compressions []string      `json:"compressions"`
	Choices      zfs.Choices   `json:"choices"`
}

// NewDataset is one to be made.
type NewDataset struct {
	In   string `json:"in"`
	Name string `json:"name"`
	// With a password it's encrypted, and locked after each start of the server.
	Password string `json:"password,omitempty"`
	zfs.Settings
}

// DatasetChange changes one. Without a rule its schedule ends.
type DatasetChange struct {
	Name     string        `json:"name"`
	Settings *zfs.Settings `json:"settings"`
	Plan     bool          `json:"change_rule"`
	Rule     *zfs.Rule     `json:"rule"`
	Hidden   *bool         `json:"hidden,omitempty"`
	// After so many days without a snapshot it gets a sign: 0 is never, -1 as for all.
	Remind *int `json:"remind_days,omitempty"`
}

// NewSnapshot is one to be made.
type NewSnapshot struct {
	Dataset  string `json:"dataset"`
	Name     string `json:"name"` // the time, if it's empty
	Children bool   `json:"children"`
}

// SnapshotsGone names those to remove.
type SnapshotsGone struct {
	Names []string `json:"names"`
}

// SnapshotBack says to what a dataset goes back.
type SnapshotBack struct {
	Name  string `json:"name"`
	Newer bool   `json:"newer"` // also if newer snapshots are gone then
}

func toolRoutes() []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, *http.Request) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, func(s *Server, _ http.ResponseWriter, q *http.Request, _ access.Who) (any, error) {
			return do(s, q)
		}}
	}
	read, change := Right{Group: "storage"}, Right{Group: "storage", Change: true, Person: true, Admin: true}
	all := func(s *Server, q *http.Request, err error) (any, error) {
		if err != nil {
			return nil, refuse(err)
		}
		ds, err := s.ZFS.Look(q.Context())
		if err != nil {
			return nil, refuse(err)
		}
		return ZFSView{ds, zfs.Compressions, s.ZFS.Choices()}, nil
	}
	snaps := func(s *Server, q *http.Request, name string, err error) (any, error) {
		if err != nil {
			return nil, refuse(err)
		}
		ss, err := s.ZFS.Snapshots(q.Context(), name)
		if err != nil {
			return nil, refuse(err)
		}
		return ss, nil
	}
	return append(datasetRoutes(read, change, all), []Route{
		r("GET", "/zfs", "The datasets of all ZFS pools that are open.", read, nil, ZFSView{}, func(s *Server, q *http.Request) (any, error) { return all(s, q, nil) }),
		r("POST", "/zfs/datasets", "Makes a dataset in another one.", change, NewDataset{}, ZFSView{}, func(s *Server, q *http.Request) (any, error) {
			var x NewDataset
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if x.Password != "" {
				if err := s.trying("Making an encrypted dataset"); err != nil {
					return nil, err
				}
			}
			return all(s, q, s.ZFS.Make(q.Context(), x.In, x.Name, x.Settings, x.Password))
		}),
		r("PUT", "/zfs/datasets", "Changes the settings of a dataset, or its schedule for snapshots.", change, DatasetChange{}, ZFSView{}, func(s *Server, q *http.Request) (any, error) {
			var x DatasetChange
			err := rest.Read(q, &x)
			if err != nil {
				return nil, err
			}
			if x.Settings != nil {
				if err := s.trying("Changing the settings of datasets"); err != nil {
					return nil, err
				}
				err = s.ZFS.Change(q.Context(), x.Name, *x.Settings)
			}
			if x.Plan && err == nil {
				err = s.ZFS.Plan(q.Context(), x.Name, x.Rule)
			}
			if x.Hidden != nil && err == nil {
				err = s.ZFS.Hide(q.Context(), x.Name, *x.Hidden)
			}
			if x.Remind != nil && err == nil {
				err = s.ZFS.Remind(q.Context(), x.Name, *x.Remind)
			}
			return all(s, q, err)
		}),
		r("PUT", "/zfs/choices", "Sets how names of snapshots made by hand begin, and after how many days without one a dataset gets a sign.", change, zfs.Choices{}, ZFSView{}, func(s *Server, q *http.Request) (any, error) {
			var x zfs.Choices
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return all(s, q, s.ZFS.Choose(x))
		}),
		r("POST", "/zfs/datasets/remove", "Removes a dataset with all files and snapshots in it.", change, SnapshotBack{}, ZFSView{}, func(s *Server, q *http.Request) (any, error) {
			var x SnapshotBack
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return all(s, q, s.ZFS.Remove(q.Context(), x.Name))
		}),
		r("GET", "/zfs/snapshots", "The snapshots of the dataset “dataset”, the newest first.", read, nil, []zfs.Snapshot{}, func(s *Server, q *http.Request) (any, error) {
			return snaps(s, q, q.URL.Query().Get("dataset"), nil)
		}),
		r("POST", "/zfs/snapshots", "Makes a snapshot.", change, NewSnapshot{}, []zfs.Snapshot{}, func(s *Server, q *http.Request) (any, error) {
			var x NewSnapshot
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			if x.Name == "" {
				x.Name = s.ZFS.Choices().Begin + time.Now().Format("2006-01-02_15.04.05")
			}
			return snaps(s, q, x.Dataset, s.ZFS.Take(q.Context(), x.Dataset, x.Name, x.Children))
		}),
		r("POST", "/zfs/snapshots/remove", "Removes snapshots. The files in the dataset stay as they are now.", change, SnapshotsGone{}, ZFSView{}, func(s *Server, q *http.Request) (any, error) {
			var x SnapshotsGone
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return all(s, q, s.ZFS.Drop(q.Context(), x.Names))
		}),
		r("POST", "/zfs/snapshots/back", "Makes a dataset as it was. What was written since then is gone.", change, SnapshotBack{}, ZFSView{}, func(s *Server, q *http.Request) (any, error) {
			var x SnapshotBack
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			err := s.ZFS.Back(q.Context(), x.Name, x.Newer)
			if errors.Is(err, zfs.ErrNewer) {
				return nil, rest.Fail(http.StatusConflict, "newer", "%v", err)
			}
			return all(s, q, err)
		}),
	}...)
}
