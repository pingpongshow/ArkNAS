package script

import "arrayinspect/internal/driver/sim"

// SimBench runs scripts on the simulated driver.
type SimBench struct {
	*sim.Sim
	all, in map[string]*sim.Disk
	file    []byte
}

func NewSimBench() *SimBench {
	b := &SimBench{all: map[string]*sim.Disk{}, in: map[string]*sim.Disk{}}
	b.Load(nil)
	return b
}

func (b *SimBench) NewDisk(name string, bytes int64, _ bool) error {
	b.all[name] = sim.NewDisk(bytes)
	b.in[name] = b.all[name]
	return nil
}
func (b *SimBench) Disk(name string) ReadWriter { return b.all[name] }
func (b *SimBench) Plug(name string, in bool) error {
	delete(b.in, name)
	if in {
		b.in[name] = b.all[name]
	}
	return nil
}
func (b *SimBench) Load(file []byte) error {
	b.file = file
	b.Sim = sim.Load("/simulated/array.dat", file, b.in)
	b.Sim.Save = func(f []byte) { b.file = f }
	return nil
}
func (b *SimBench) File() []byte { return b.file }
func (b *SimBench) Open(slot int) (Device, error) {
	d, err := b.Sim.Open(slot)
	if err != nil {
		return nil, err
	}
	return d, nil
}
func (b *SimBench) Partly() error { b.Advance(1000); return nil }
func (b *SimBench) Wait(int) error {
	for b.Advance(1 << 20) {
	}
	return nil
}
func (b *SimBench) Close() error { return nil }
