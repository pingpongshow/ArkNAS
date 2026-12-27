// Command arknas-release makes signing keys, signs system images and packs
// update files. It runs on the maintainer's computer, never on a server.
package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"arrayinspect/cmd/arknas-release/finish"
	"arrayinspect/internal/bundle"
	"arrayinspect/internal/extra"
	"arrayinspect/internal/settings"
)

func fail(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "arknas-release:", err)
		os.Exit(1)
	}
}

type keyFile = finish.Key

func readKey(p string) (keyFile, ed25519.PrivateKey) {
	k, key, err := finish.ReadKey(p)
	if err != nil {
		fail(fmt.Errorf("%s: %w", p, err))
	}
	return k, key
}

func writeNew(p string, v any) {
	b, err := json.Marshal(v)
	fail(err)
	f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	fail(err)
	_, err = f.Write(b)
	fail(err)
	fail(f.Close())
}

func main() {
	keys := flag.String("keys", "private/keys", "folder with the signing keys")
	version := flag.String("version", "", "version, for sign")
	build := flag.Int64("build", 0, "build number, for sign")
	kernel := flag.String("kernel", "", "kernel version, for sign")
	notes := flag.String("notes", "", "file that says what is new, for sign")
	key := flag.String("key", "", "file with the release key, for finish; - reads it from the standard input")
	trusted := flag.String("trust", "os/trust.json", "file that names the root key, for open and finish")
	try := flag.Bool("test", false, "for finish: sign with a new key that only this copy trusts, for tests")
	serial := flag.Uint("serial", 1, "release key serial number, for keys")
	flag.Usage = func() {
		fmt.Fprintln(os.Stderr, "Usage: arknas-release [options] keys | trust | sign FOLDER | stick IMAGE | pack FOLDER FILE | package FOLDER FILE | list FOLDER | open UPDATE FOLDER | finish BUILD FOLDER | check | settings")
		flag.PrintDefaults()
	}
	flag.Parse()
	root, rel := filepath.Join(*keys, "root.json"), filepath.Join(*keys, "release.json")
	switch flag.Arg(0) {
	case "keys": // makes whichever of the two keys doesn't exist yet
		fail(os.MkdirAll(*keys, 0o700))
		seed := func() []byte {
			b := make([]byte, ed25519.SeedSize)
			_, err := rand.Read(b)
			fail(err)
			return b
		}
		if _, err := os.Stat(root); os.IsNotExist(err) {
			writeNew(root, keyFile{Seed: seed()})
		}
		if _, err := os.Stat(rel); os.IsNotExist(err) {
			_, r := readKey(root)
			s := seed()
			pub := ed25519.NewKeyFromSeed(s).Public().(ed25519.PublicKey)
			writeNew(rel, keyFile{Serial: uint32(*serial), Seed: s, Cert: bundle.Certify(r, uint32(*serial), pub)})
		}
	case "trust":
		_, r := readKey(root)
		k, _ := readKey(rel)
		fail(json.NewEncoder(os.Stdout).Encode(bundle.Trust{Root: r.Public().(ed25519.PublicKey), MinSerial: k.Serial}))
	case "sign":
		dir := flag.Arg(1)
		m := bundle.Manifest{Product: "ArkNAS", Version: *version, Build: *build, Kernel: *kernel, Settings: settings.Current(), Files: map[string]bundle.File{}}
		if *notes != "" {
			b, err := os.ReadFile(*notes)
			fail(err)
			if len(b) > 40<<10 {
				fail(errors.New("the notes are too long"))
			}
			m.Notes = string(b)
		}
		for _, n := range bundle.Required {
			f, err := os.Open(filepath.Join(dir, n))
			fail(err)
			h := sha256.New()
			size, err := io.Copy(h, f)
			fail(err)
			f.Close()
			m.Files[n] = bundle.File{Size: size, SHA256: hex.EncodeToString(h.Sum(nil))}
		}
		b, err := json.MarshalIndent(m, "", " ")
		fail(err)
		k, p := readKey(rel)
		sig, err := bundle.Sign(b, p, k.Serial, k.Cert)
		fail(err)
		_, r := readKey(root)
		_, err = bundle.Verify(b, sig, bundle.Trust{Root: r.Public().(ed25519.PublicKey), MinSerial: k.Serial})
		fail(err)
		fail(os.WriteFile(filepath.Join(dir, bundle.ManifestName), b, 0o644))
		fail(os.WriteFile(filepath.Join(dir, bundle.SigName), sig, 0o644))
	case "stick": // signs the image of a whole stick, for the program that writes it
		f, err := os.Open(flag.Arg(1))
		fail(err)
		h := sha256.New()
		size, err := io.Copy(h, f)
		fail(err)
		k, p := readKey(rel)
		b, err := bundle.SignStick(bundle.Stick{Version: *version, Build: *build, Size: size, SHA256: hex.EncodeToString(h.Sum(nil))}, p, k.Serial, k.Cert)
		fail(err)
		fail(os.WriteFile(flag.Arg(1)+".sig", b, 0o644))
	case "package": // signs a folder's content.squashfs with its package.json, and packs both
		dir := flag.Arg(1)
		b, err := os.ReadFile(filepath.Join(dir, "package.json"))
		fail(err)
		var p bundle.Package
		fail(json.Unmarshal(b, &p))
		f, err := os.Open(filepath.Join(dir, "content.squashfs"))
		fail(err)
		h := sha256.New()
		p.Size, err = io.Copy(h, f)
		fail(err)
		p.SHA256 = hex.EncodeToString(h.Sum(nil))
		k, key := readKey(rel)
		s, err := bundle.SignPackage(p, key, k.Serial, k.Cert)
		fail(err)
		_, err = f.Seek(0, 0)
		fail(err)
		out, err := os.Create(flag.Arg(2))
		fail(err)
		fail(extra.Pack(out, s, f))
		fail(out.Close())
	case "list": // writes which packages there are for each kernel, next to them
		_, root := readKey(root)
		fs, err := filepath.Glob(filepath.Join(flag.Arg(1), "*.pkg"))
		fail(err)
		all := map[string][]extra.Offer{}
		for _, n := range fs {
			f, err := os.Open(n)
			fail(err)
			p, _, err := extra.Unpack(f, bundle.Trust{Root: root.Public().(ed25519.PublicKey)})
			fail(err)
			f.Close()
			k := p.Name + "-" + p.Kernel + ".json"
			all[k] = append(all[k], extra.OfferOf(p, filepath.Base(n)))
		}
		for n, l := range all {
			b, err := json.Marshal(l)
			fail(err)
			fail(os.WriteFile(filepath.Join(flag.Arg(1), n), b, 0o644))
			fmt.Println(n, len(l))
		}
	case "open", "check", "finish":
		t, err := finish.ReadTrust(*trusted)
		fail(err)
		switch flag.Arg(0) {
		case "open": // checks an update file and unpacks it
			fail(finish.Open(flag.Arg(1), flag.Arg(2), t))
		case "check": // whether servers accept what -key signs
			fail(finish.Check(*key, t))
		case "finish": // makes all files of a release out of what was built without keys
			fail(finish.Finish(flag.Arg(1), flag.Arg(2), *key, *notes, t, *try))
		}
	case "settings": // the format of the settings that this version writes
		fmt.Println(settings.Current())
	case "pack":
		fail(finish.Pack(flag.Arg(1), flag.Arg(2)))
	default:
		flag.Usage()
		os.Exit(2)
	}
}
