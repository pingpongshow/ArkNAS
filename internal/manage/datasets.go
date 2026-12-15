package manage

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"arrayinspect/internal/access"
	"arrayinspect/internal/rest"
	"arrayinspect/internal/task"
	"arrayinspect/internal/zfs"
)

// FolderSet is the kind of task that turns a folder into a dataset.
const FolderSet = "zfs folder"

// DatasetRename gives a dataset another name in the same place.
type DatasetRename struct {
	Name string `json:"name"`
	To   string `json:"to"`
}

// DatasetKey opens an encrypted dataset. It isn't kept, and not written anywhere.
type DatasetKey struct {
	Name string `json:"name"`
	Key  string `json:"key,omitempty"`  // the password, or the key in hexadecimal digits
	File []byte `json:"file,omitempty"` // a key that is a file
}

// SnapshotHold protects snapshots from being removed, or ends that.
type SnapshotHold struct {
	Names []string `json:"names"`
	Hold  bool     `json:"hold"`
}

// SnapshotClone makes a dataset from a snapshot.
type SnapshotClone struct {
	Name string `json:"name"` // the snapshot
	In   string `json:"in"`   // the dataset in which the new one will be
	To   string `json:"to"`   // its name there
}

// DatasetFolder is a folder that becomes a dataset.
type DatasetFolder struct {
	Dataset string `json:"dataset"`
	Folder  string `json:"folder"`
}

// FolderTask does it.
func (s *Server) FolderTask(ctx context.Context, t task.Task, step task.Step) error {
	var x DatasetFolder
	if err := json.Unmarshal(t.Args, &x); err != nil {
		return err
	}
	return s.ZFS.Convert(ctx, x.Dataset, x.Folder, step)
}

// FolderUses lists who knows folders by their names: containers, machines, and settings.
func (s *Server) FolderUses(ctx context.Context) ([]zfs.Use, error) {
	var out []zfs.Use
	add := func(who, folder string, runs bool) {
		if folder != "" {
			out = append(out, zfs.Use{Who: who, Folder: folder, Runs: runs})
		}
	}
	us, err := s.Docker.Units(ctx)
	if err != nil {
		if s.Docker.Settings().Enabled {
			return nil, fmt.Errorf("it isn't known which containers use it, because Docker can't be asked: %w", err)
		}
		us = s.Docker.Described()
	}
	for _, u := range us {
		for _, f := range u.Folders {
			add("the container "+u.Title, f, u.Runs)
		}
	}
	ms, err := s.VMs.Places()
	if err != nil && s.VMs.Settings().Enabled {
		return nil, err
	}
	for _, m := range ms {
		for _, f := range m.Files {
			add("the machine "+m.Name, f, m.Runs)
		}
	}
	v := s.VMs.Settings()
	add("the settings of machines", v.Folder, false)
	add("the settings of machines", v.Discs, false)
	b := s.Saves.Settings()
	add("the backup of containers", b.To, false)
	if b.On {
		add("the backup of containers", "/mnt/user/"+b.Share, false)
	}
	for _, f := range append(b.Also, b.Skip...) {
		add("the backup of containers", f, false)
	}
	return out, nil
}

func datasetRoutes(read, change Right, all func(*Server, *http.Request, error) (any, error)) []Route {
	r := func(method, path, says string, right Right, in, out any, do func(*Server, *http.Request, access.Who) (any, error)) Route {
		return Route{rest.Route{Method: method, Path: path, Says: says, In: in, Out: out}, right, func(s *Server, _ http.ResponseWriter, q *http.Request, who access.Who) (any, error) {
			return do(s, q, who)
		}}
	}
	return []Route{
		r("POST", "/zfs/datasets/rename", "Gives a dataset another name in the same place. It's refused if a container, a machine or a setting knows it by the old one, or files in it are open.", change, DatasetRename{}, ZFSView{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x DatasetRename
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return all(s, q, s.ZFS.Rename(q.Context(), x.Name, x.To))
		}),
		r("POST", "/zfs/datasets/lock", "Closes an encrypted dataset and forgets its key, if nothing uses it.", change, SnapshotBack{}, ZFSView{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x SnapshotBack
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return all(s, q, s.ZFS.Lock(q.Context(), x.Name))
		}),
		r("POST", "/zfs/datasets/unlock", "Opens an encrypted dataset. The key is kept only in memory, by ZFS itself.", change, DatasetKey{}, ZFSView{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x DatasetKey
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			key := x.File
			if len(key) == 0 {
				key = []byte(x.Key)
			}
			return all(s, q, s.ZFS.Unlock(q.Context(), x.Name, key))
		}),
		r("POST", "/zfs/datasets/promote", "Makes a dataset that was made from a snapshot independent. The other one depends on it from then on.", change, SnapshotBack{}, ZFSView{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x SnapshotBack
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return all(s, q, s.ZFS.Promote(q.Context(), x.Name))
		}),
		r("POST", "/zfs/snapshots/hold", "Protects snapshots from being removed, also by the schedule, or ends that.", change, SnapshotHold{}, ZFSView{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x SnapshotHold
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return all(s, q, s.ZFS.Hold(q.Context(), x.Names, x.Hold))
		}),
		r("POST", "/zfs/snapshots/clone", "Makes a dataset from a snapshot. At first it needs no room of its own.", change, SnapshotClone{}, ZFSView{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			var x SnapshotClone
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return all(s, q, s.ZFS.Clone(q.Context(), x.Name, x.In, x.To))
		}),
		r("GET", "/zfs/folders", "The folders directly in the dataset “dataset”, and which of them can't become datasets.", read, nil, []zfs.Folder{}, func(s *Server, q *http.Request, _ access.Who) (any, error) {
			fs, err := s.ZFS.Folders(q.Context(), q.URL.Query().Get("dataset"))
			if err != nil {
				return nil, refuse(err)
			}
			return fs, nil
		}),
		r("POST", "/zfs/folders", "Turns a folder into a dataset with the same name. Everything is copied and compared before the old files go.", change, DatasetFolder{}, Accepted{}, func(s *Server, q *http.Request, who access.Who) (any, error) {
			var x DatasetFolder
			if err := rest.Read(q, &x); err != nil {
				return nil, err
			}
			return accept(s.Tasks.Add(FolderSet, x.Dataset+"/"+x.Folder, who.Name, x))
		}),
	}
}
