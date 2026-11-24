package mtpservice

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"sync"

	api "ux-music-sidecar/api/generated/go"
	"ux-music-sidecar/internal/apicore"
	"ux-music-sidecar/pkg/mtp"
)

// ProductionBackend wraps the public pkg/mtp manager. That manager selects the
// first available device; multi-device enumeration requires a lower-level API.
// Create one adapter per manager and do not share the manager with legacy App.
type ProductionBackend struct {
	mu      sync.Mutex
	manager *mtp.Manager
	device  api.MtpDevice
	opened  bool
}

func NewProductionBackend(manager *mtp.Manager) *ProductionBackend {
	if manager == nil {
		manager = mtp.NewManager()
	}
	return &ProductionBackend{manager: manager}
}

var _ MtpBackend = (*ProductionBackend)(nil)

type backendEntry struct {
	Storage uint32 `json:"storage"`
	Path    string `json:"path"`
}

func encodeEntry(storage uint32, p string) string {
	return "mtpe_" + base64.RawURLEncoding.EncodeToString(raw(backendEntry{storage, path.Clean("/" + p)}))
}
func decodeEntry(id string) (backendEntry, error) {
	var out backendEntry
	if len(id) < 5 || id[:5] != "mtpe_" {
		return out, apicore.NotFound()
	}
	b, e := base64.RawURLEncoding.DecodeString(id[5:])
	if e != nil || json.Unmarshal(b, &out) != nil || out.Path == "/" || path.Clean(out.Path) != out.Path || !path.IsAbs(out.Path) {
		return out, apicore.NotFound()
	}
	return out, nil
}
func storageNumber(id string) (uint32, error) {
	n, e := strconv.ParseUint(id, 10, 32)
	if e != nil {
		return 0, apicore.NotFound()
	}
	return uint32(n), nil
}
func (b *ProductionBackend) known(id string) error {
	if !b.opened || b.device.DeviceId != id {
		return ErrDisconnected
	}
	return nil
}
func (b *ProductionBackend) deviceError(e error) error {
	if e == nil {
		return nil
	}
	if _, probe := b.manager.FetchStorages(); probe != nil {
		b.opened = false
		_ = b.manager.Dispose()
		return errors.Join(ErrDisconnected, e)
	}
	return e
}
func (b *ProductionBackend) Devices(ctx context.Context) ([]api.MtpDevice, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if e := b.manager.Initialize(); e != nil {
		return nil, apicore.DependencyUnavailable()
	}
	info, e := b.manager.FetchDeviceInfo()
	if e != nil {
		return nil, b.deviceError(e)
	}
	mtpInfo, _ := info["mtpDeviceInfo"].(map[string]interface{})
	usbInfo, _ := info["usbDeviceInfo"].(map[string]interface{})
	text := func(m map[string]interface{}, k string) *string {
		v, ok := m[k].(string)
		if !ok || v == "" {
			return nil
		}
		return &v
	}
	d := api.MtpDevice{DeviceId: "dev_mtp_" + digest(info)[:32], DisplayName: "MTP Device", Connected: true, Manufacturer: text(mtpInfo, "Manufacturer"), Model: text(mtpInfo, "Model"), DeviceVersion: text(mtpInfo, "DeviceVersion"), SerialNumber: text(mtpInfo, "SerialNumber"), Product: text(usbInfo, "Product")}
	if d.Model != nil {
		d.DisplayName = *d.Model
	} else if d.Product != nil {
		d.DisplayName = *d.Product
	}
	b.device = d
	return []api.MtpDevice{d}, nil
}
func (b *ProductionBackend) Open(ctx context.Context, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return e
	}
	if b.device.DeviceId != id {
		return apicore.NotFound()
	}
	if e := b.manager.Initialize(); e != nil {
		return errors.Join(ErrDisconnected, e)
	}
	b.opened = true
	return nil
}
func (b *ProductionBackend) Close(ctx context.Context, id string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := b.known(id); e != nil {
		return e
	}
	e := b.manager.Dispose()
	b.opened = false
	return e
}
func (b *ProductionBackend) Eject(ctx context.Context, id string) error { return b.Close(ctx, id) }
func (b *ProductionBackend) Storages(ctx context.Context, id string) ([]api.MtpStorage, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if e := b.known(id); e != nil {
		return nil, e
	}
	v, e := b.manager.FetchStorages()
	if e != nil {
		return nil, b.deviceError(e)
	}
	out := []api.MtpStorage{}
	for _, s := range v {
		if s.Info.MaxCapability < 0 || s.Info.FreeSpaceInBytes < 0 {
			return nil, apicore.InternalError()
		}
		out = append(out, api.MtpStorage{StorageId: strconv.FormatUint(uint64(s.ID), 10), DisplayName: s.Info.StorageDescription, Capacity: strconv.FormatInt(s.Info.MaxCapability, 10), FreeBytes: strconv.FormatInt(s.Info.FreeSpaceInBytes, 10)})
	}
	return out, nil
}
func (b *ProductionBackend) Entries(ctx context.Context, id, storage, parent string) ([]api.MtpEntry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return nil, e
	}
	if e := b.known(id); e != nil {
		return nil, e
	}
	number, e := storageNumber(storage)
	if e != nil {
		return nil, e
	}
	folder := "/"
	if parent != "" {
		p, e := decodeEntry(parent)
		if e != nil || p.Storage != number {
			return nil, apicore.NotFound()
		}
		folder = p.Path
	}
	v, e := b.manager.Walk(mtp.WalkOptions{StorageID: number, FullPath: folder})
	if e != nil {
		return nil, b.deviceError(e)
	}
	out := []api.MtpEntry{}
	for _, f := range v {
		x := api.MtpEntry{EntryId: encodeEntry(number, f.Path), StorageId: storage, Name: f.Name, Kind: "file"}
		if parent != "" {
			p := parent
			x.ParentEntryId = &p
		}
		if f.IsFolder {
			x.Kind = "directory"
		} else {
			if f.Size < 0 {
				return nil, apicore.InternalError()
			}
			size := strconv.FormatInt(f.Size, 10)
			x.ByteSize = &size
		}
		out = append(out, x)
	}
	return out, nil
}
func (b *ProductionBackend) Mkdir(ctx context.Context, id, storage, parent, name string) (api.MtpEntry, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return api.MtpEntry{}, e
	}
	if e := b.known(id); e != nil {
		return api.MtpEntry{}, e
	}
	if !safeName(name) {
		return api.MtpEntry{}, apicore.InvalidRequest()
	}
	number, e := storageNumber(storage)
	if e != nil {
		return api.MtpEntry{}, e
	}
	folder := "/"
	if parent != "" {
		p, e := decodeEntry(parent)
		if e != nil || p.Storage != number {
			return api.MtpEntry{}, apicore.NotFound()
		}
		folder = p.Path
	}
	destination := path.Join(folder, name)
	if e = b.manager.MakeDirectory(mtp.MakeDirOptions{StorageID: number, FullPath: destination}); e != nil {
		return api.MtpEntry{}, b.deviceError(e)
	}
	out := api.MtpEntry{EntryId: encodeEntry(number, destination), StorageId: storage, Name: name, Kind: "directory"}
	if parent != "" {
		out.ParentEntryId = &parent
	}
	return out, nil
}
func (b *ProductionBackend) Delete(ctx context.Context, id, entry string, recursive bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := b.known(id); e != nil {
		return e
	}
	p, e := decodeEntry(entry)
	if e != nil {
		return e
	}
	if !recursive {
		parent, e := b.manager.Walk(mtp.WalkOptions{StorageID: p.Storage, FullPath: path.Dir(p.Path)})
		if e != nil {
			return b.deviceError(e)
		}
		for _, v := range parent {
			if v.Path == p.Path && v.IsFolder {
				children, e := b.manager.Walk(mtp.WalkOptions{StorageID: p.Storage, FullPath: p.Path})
				if e != nil {
					return b.deviceError(e)
				}
				if len(children) > 0 {
					return reason(apicore.PreconditionFailed(), "recursiveRequired")
				}
			}
		}
	}
	return b.deviceError(b.manager.DeleteFile(mtp.DeleteOptions{StorageID: p.Storage, Files: []string{p.Path}}))
}
func (b *ProductionBackend) Upload(ctx context.Context, id, storage, local, destination string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := b.known(id); e != nil {
		return e
	}
	number, e := storageNumber(storage)
	if e != nil {
		return e
	}
	if !safeName(path.Base(destination)) {
		return apicore.InvalidRequest()
	}
	if !path.IsAbs(destination) || path.Clean(destination) != destination {
		// Destinations are storage-rooted device paths; a relative or
		// uncleaned one could resolve outside the intended folder tree.
		return apicore.InvalidRequest()
	}
	source := local
	if filepath.Base(local) != path.Base(destination) {
		dir, e := os.MkdirTemp("", "mtp-upload-")
		if e != nil {
			return e
		}
		defer os.RemoveAll(dir)
		source = filepath.Join(dir, path.Base(destination))
		in, e := os.Open(local)
		if e != nil {
			return e
		}
		defer in.Close()
		out, e := os.OpenFile(source, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return e
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	return b.deviceError(b.manager.UploadFiles(mtp.TransferOptions{StorageID: number, Sources: []string{source}, Destination: path.Dir(destination)}, nil, nil))
}
func (b *ProductionBackend) Download(ctx context.Context, id, entry, destination string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := b.known(id); e != nil {
		return e
	}
	p, e := decodeEntry(entry)
	if e != nil {
		return e
	}
	dir, e := os.MkdirTemp(filepath.Dir(destination), "mtp-native-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	if e = b.manager.DownloadFiles(mtp.TransferOptions{StorageID: p.Storage, Sources: []string{p.Path}, Destination: dir}, nil, nil); e != nil {
		return b.deviceError(e)
	}
	if e = ctx.Err(); e != nil {
		return e
	}
	return os.Rename(filepath.Join(dir, path.Base(p.Path)), destination)
}
