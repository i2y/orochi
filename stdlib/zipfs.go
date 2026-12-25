package stdlib

import (
	"archive/zip"
	"compress/flate"
	"encoding/binary"
	"errors"
	"hash"
	"hash/crc32"
	"io"
	"io/fs"
	"strings"
	"sync"
	"time"
	"unsafe"
)

// zipFS is a read-only fs.FS of a zip that internal/stdlibzip wrote. It
// answers as archive/zip's fs.FS does, but costs a byte slice of the
// central directory and one uint32 for each entry, where archive/zip
// allocates a File and a name for each entry and builds a sorted index at
// the first Open. Every process of the orochi command opens the library
// to look for os.py, so that cost is paid at every start-up.
//
// The index relies on how stdlibzip.Write makes a zip: every directory has
// an entry of its own, the entries are sorted by directory, then by name,
// every extra field is the extended timestamp, and the methods are Store
// and Deflate. newZipFS checks all of it, and the caller falls back to
// archive/zip for a zip that does not hold, so no answer depends on it.
//
// What a file reads, its checks and the time zone of its header follow
// archive/zip of Go's standard library (checksumReader, the pool of flate
// readers, timeZone), under the license of Go (THIRD_PARTY_NOTICES.md,
// section 9).
type zipFS struct {
	r    io.ReaderAt // the whole zip
	all  string      // the bytes of the whole zip, or empty
	size int64
	cd   string   // the central directory
	offs []uint32 // the offset in cd of the header of each entry

	// trusted is whether the zip is one that this package embeds.
	trusted bool
}

const (
	zipDirectoryHeaderSig = 0x02014b50
	zipFileHeaderSig      = 0x04034b50
	zipEndSig             = 0x06054b50
	zipDirectoryHeaderLen = 46
	zipFileHeaderLen      = 30
	zipEndLen             = 22
	zipDataDescriptorSig  = 0x08074b50
	zipDataDescriptorLen  = 16
	zipExtTimeID          = 0x5455
	zipFlagDescriptor     = 0x8
	zipFlagUTF8           = 0x800
)

// newZipFS indexes the zip of size bytes at r. whole is the zip's bytes
// when r reads them from memory, so that the central directory need not be
// copied; it may be empty. It returns an error when the zip is not of the
// form that zipFS answers exactly as archive/zip does. The names and the other
// fields of the entries of a trusted zip, one that this package embeds, are
// not checked, as that would take longer than all the lookups of a start: the
// tests check them.
func newZipFS(r io.ReaderAt, size int64, whole string, trusted bool) (*zipFS, error) {
	if size < zipEndLen || size > 1<<32-1 {
		return nil, errors.New("size out of range")
	}
	var end [zipEndLen]byte
	if _, err := r.ReadAt(end[:], size-zipEndLen); err != nil {
		return nil, err
	}
	le := binary.LittleEndian
	count := int(le.Uint16(end[10:]))
	cdSize := int64(le.Uint32(end[12:]))
	cdOff := int64(le.Uint32(end[16:]))
	switch {
	case le.Uint32(end[0:]) != zipEndSig:
		return nil, errors.New("no end of central directory record, or it has a comment")
	case le.Uint16(end[4:]) != 0 || le.Uint16(end[6:]) != 0 || int(le.Uint16(end[8:])) != count || le.Uint16(end[20:]) != 0:
		return nil, errors.New("multiple disks or a comment")
	case count == 0xffff || cdSize == 0xffffffff || cdOff == 0xffffffff:
		return nil, errors.New("zip64")
	case cdOff+cdSize != size-zipEndLen:
		return nil, errors.New("central directory not before the end record")
	}
	z := &zipFS{r: r, size: size, offs: make([]uint32, 0, count), trusted: trusted}
	if whole != "" {
		z.all = whole
		z.cd = whole[cdOff : cdOff+cdSize]
	} else {
		buf := make([]byte, cdSize)
		if _, err := r.ReadAt(buf, cdOff); err != nil {
			return nil, err
		}
		// buf is not written again, so that cd may share it.
		z.cd = unsafe.String(unsafe.SliceData(buf), len(buf))
	}
	pos := 0
	var prevDir, prevElem string
	for i := range count {
		if pos+zipDirectoryHeaderLen > len(z.cd) {
			return nil, errors.New("truncated central directory")
		}
		h := z.cd[pos:]
		nameLen := int(le16(h[28:]))
		extraLen := int(le16(h[30:]))
		commentLen := int(le16(h[32:]))
		end := zipDirectoryHeaderLen + nameLen + extraLen + commentLen
		if pos+end > len(z.cd) {
			return nil, errors.New("truncated central directory")
		}
		if trusted && le32(h[0:]) == zipDirectoryHeaderSig {
			z.offs = append(z.offs, uint32(pos))
			pos += end
			continue
		}
		method := le16(h[10:])
		switch {
		case le32(h[0:]) != zipDirectoryHeaderSig:
			return nil, errors.New("bad directory header")
		case le16(h[8:])&^(zipFlagDescriptor|zipFlagUTF8) != 0:
			return nil, errors.New("unsupported flags")
		case method != zip.Store && method != zip.Deflate:
			return nil, errors.New("unsupported method")
		case le32(h[20:]) == 0xffffffff || le32(h[24:]) == 0xffffffff || le32(h[42:]) == 0xffffffff:
			return nil, errors.New("zip64")
		case commentLen != 0:
			return nil, errors.New("entry comment")
		case int64(le32(h[42:])) >= cdOff:
			return nil, errors.New("local header outside the file data")
		}
		name := h[zipDirectoryHeaderLen : zipDirectoryHeaderLen+nameLen]
		if extraLen != 0 && !isExtTime(h[zipDirectoryHeaderLen+nameLen:end]) {
			return nil, errors.New("unsupported extra field")
		}
		trimmed := strings.TrimSuffix(name, "/")
		if !fs.ValidPath(trimmed) || trimmed == "." || strings.IndexByte(name, '\\') >= 0 || hasHighByte(name) {
			return nil, errors.New("name not of a clean ASCII path")
		}
		dir, elem := splitName(name)
		if i > 0 {
			if c := strings.Compare(dir, prevDir); c < 0 || c == 0 && strings.Compare(elem, prevElem) <= 0 {
				return nil, errors.New("entries not sorted, or duplicated")
			}
		}
		prevDir, prevElem = dir, elem
		z.offs = append(z.offs, uint32(pos))
		pos += end
	}
	if pos != len(z.cd) {
		return nil, errors.New("central directory has more than its entries")
	}
	if trusted {
		return z, nil
	}
	// Every directory that holds an entry has an entry of its own, which
	// archive/zip would otherwise make up.
	var lastDir string
	for i := range z.offs {
		dir, _ := splitName(z.name(i))
		if i > 0 && dir == lastDir || dir == "." {
			lastDir = dir
			continue
		}
		lastDir = dir
		if j := z.lookup(dir); j < 0 || !strings.HasSuffix(z.name(j), "/") {
			return nil, errors.New("directory without an entry")
		}
	}
	return z, nil
}

func hasHighByte(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return true
		}
	}
	return false
}

func le16(s string) uint16 { return uint16(s[0]) | uint16(s[1])<<8 }
func le32(s string) uint32 { return uint32(le16(s)) | uint32(le16(s[2:]))<<16 }

// isExtTime reports whether extra is just the extended timestamp field
// that archive/zip's Writer adds to an entry with a Modified time.
func isExtTime(extra string) bool {
	return len(extra) == 9 && le16(extra) == zipExtTimeID && le16(extra[2:]) == 5 && extra[4]&1 != 0
}

// splitName splits the name of an entry into its directory, "." for the
// root, and its last element, as archive/zip's fs.FS does.
func splitName(name string) (dir, elem string) {
	name = strings.TrimSuffix(name, "/")
	i := strings.LastIndexByte(name, '/')
	if i < 0 {
		return ".", name
	}
	return name[:i], name[i+1:]
}

// name returns the name of entry i, with the slash of a directory.
func (z *zipFS) name(i int) string {
	h := z.cd[z.offs[i]:]
	return h[zipDirectoryHeaderLen : zipDirectoryHeaderLen+int(le16(h[28:]))]
}

// lookup returns the entry of a file or directory name, which is valid and
// not ".", or -1.
func (z *zipFS) lookup(name string) int {
	dir, elem := splitName(name)
	lo, hi := 0, len(z.offs)
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		mdir, melem := splitName(z.name(m))
		c := strings.Compare(mdir, dir)
		if c == 0 {
			c = strings.Compare(melem, elem)
		}
		if c < 0 {
			lo = m + 1
		} else {
			hi = m
		}
	}
	if lo < len(z.offs) {
		if n := z.name(lo); n == name || len(n) == len(name)+1 && n[len(name)] == '/' && n[:len(name)] == name {
			return lo
		}
	}
	return -1
}

// children returns the entries [lo, hi) that are in the directory dir.
func (z *zipFS) children(dir string) (lo, hi int) {
	search := func(after bool) int {
		lo, hi := 0, len(z.offs)
		for lo < hi {
			m := int(uint(lo+hi) >> 1)
			mdir, _ := splitName(z.name(m))
			c := strings.Compare(mdir, dir)
			if c < 0 || c == 0 && after {
				lo = m + 1
			} else {
				hi = m
			}
		}
		return lo
	}
	return search(false), search(true)
}

// header returns the FileHeader of entry i as archive/zip's reader makes it
// from the central directory.
func (z *zipFS) header(i int) *zip.FileHeader {
	h := z.cd[z.offs[i]:]
	nameLen := int(le16(h[28:]))
	extraLen := int(le16(h[30:]))
	f := &zip.FileHeader{
		Name:               h[zipDirectoryHeaderLen : zipDirectoryHeaderLen+nameLen],
		CreatorVersion:     le16(h[4:]),
		ReaderVersion:      le16(h[6:]),
		Flags:              le16(h[8:]),
		Method:             le16(h[10:]),
		ModifiedTime:       le16(h[12:]),
		ModifiedDate:       le16(h[14:]),
		CRC32:              le32(h[16:]),
		CompressedSize:     le32(h[20:]),
		UncompressedSize:   le32(h[24:]),
		CompressedSize64:   uint64(le32(h[20:])),
		UncompressedSize64: uint64(le32(h[24:])),
		ExternalAttrs:      le32(h[38:]),
	}
	if extraLen != 0 {
		extra := h[zipDirectoryHeaderLen+nameLen : zipDirectoryHeaderLen+nameLen+extraLen]
		f.Extra = []byte(extra)
		f.Modified = time.Unix(int64(le32(extra[5:])), 0)
	}
	msdos := time.Date(int(f.ModifiedDate>>9+1980), time.Month(f.ModifiedDate>>5&0xf), int(f.ModifiedDate&0x1f),
		int(f.ModifiedTime>>11), int(f.ModifiedTime>>5&0x3f), int(f.ModifiedTime&0x1f*2), 0, time.UTC)
	switch {
	case extraLen == 0:
		f.Modified = msdos
	case f.ModifiedTime != 0 || f.ModifiedDate != 0:
		f.Modified = f.Modified.In(zoneOf(msdos.Sub(f.Modified)))
	default:
		f.Modified = f.Modified.UTC()
	}
	return f
}

// zoneOf is archive/zip's timeZone: the zone that the difference of the
// MS-DOS and the extended timestamps suggests.
func zoneOf(offset time.Duration) *time.Location {
	offset = offset.Round(15 * time.Minute)
	if offset < -12*time.Hour || 14*time.Hour < offset {
		offset = 0
	}
	return time.FixedZone("", int(offset/time.Second))
}

// dirEntry is the fs.FileInfo and fs.DirEntry of a directory, as archive/zip
// has them: mode dr-xr-xr-x, size 0, the time of its entry when it has one.
// Entry -1 is the root.
type dirEntry struct {
	z *zipFS
	i int
}

func (d dirEntry) Name() string {
	if d.i < 0 {
		return "."
	}
	_, elem := splitName(d.z.name(d.i))
	return elem
}
func (d dirEntry) Size() int64       { return 0 }
func (d dirEntry) Mode() fs.FileMode { return fs.ModeDir | 0555 }
func (d dirEntry) Type() fs.FileMode { return fs.ModeDir }
func (d dirEntry) IsDir() bool       { return true }
func (d dirEntry) Sys() any          { return nil }
func (d dirEntry) ModTime() time.Time {
	if d.i < 0 {
		return time.Time{}
	}
	return d.z.header(d.i).Modified.UTC()
}
func (d dirEntry) Info() (fs.FileInfo, error) { return d, nil }
func (d dirEntry) String() string             { return fs.FormatDirEntry(d) }

// entryInfo returns the FileInfo of entry i; for a file it is archive/zip's
// own, which is also its fs.DirEntry.
func (z *zipFS) entryInfo(i int) fs.FileInfo {
	if strings.HasSuffix(z.name(i), "/") {
		return dirEntry{z, i}
	}
	return z.header(i).FileInfo()
}

// find returns the entry of name, which is valid, or an error as
// archive/zip's Open gives. The root is entry -1.
func (z *zipFS) find(name string) (int, error) {
	if name == "." {
		return -1, nil
	}
	i := z.lookup(name)
	if i < 0 {
		return 0, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return i, nil
}

// bodyOffset returns the offset of the data of file entry i, from the
// local header, which may have an extra field that the central one does not.
func (z *zipFS) bodyOffset(i int) (int64, error) {
	headerOffset := int64(le32(z.cd[z.offs[i]+42:]))
	var buf [zipFileHeaderLen]byte
	if _, err := z.r.ReadAt(buf[:], headerOffset); err != nil {
		return 0, err
	}
	if binary.LittleEndian.Uint32(buf[:]) != zipFileHeaderSig {
		return 0, zip.ErrFormat
	}
	return headerOffset + zipFileHeaderLen + int64(binary.LittleEndian.Uint16(buf[26:])) + int64(binary.LittleEndian.Uint16(buf[28:])), nil
}

func (z *zipFS) Open(name string) (fs.File, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	i, err := z.find(name)
	if err != nil {
		return nil, err
	}
	if i < 0 || strings.HasSuffix(z.name(i), "/") {
		lo, hi := z.children(name)
		return &zipDir{z: z, entry: dirEntry{z, i}, name: name, lo: lo, hi: hi, next: lo}, nil
	}
	return z.openFile(i)
}

// ReadString returns the data of the file name as a part of the zip in
// memory, or false when the file is not stored as it is, the zip is not in
// memory, the checksum is wrong, or there is no such file.
func (z *zipFS) ReadString(name string) (string, bool) {
	if z.all == "" || !fs.ValidPath(name) {
		return "", false
	}
	i, err := z.find(name)
	if err != nil || i < 0 || strings.HasSuffix(z.name(i), "/") {
		return "", false
	}
	h := z.cd[z.offs[i]:]
	size := int64(le32(h[20:]))
	body, err := z.bodyOffset(i)
	if err != nil || le16(h[10:]) != zip.Store || int64(le32(h[24:])) != size || body+size > int64(len(z.all)) {
		return "", false
	}
	data := z.all[body : body+size]
	if crc32.ChecksumIEEE(unsafe.Slice(unsafe.StringData(data), len(data))) != le32(h[16:]) {
		return "", false
	}
	return data, true
}

// OwnsString reports whether data is a part of the memory of the zip, and the zip
// one that this package embeds: whatever has given data to the caller, it is then
// of the library.
func (z *zipFS) OwnsString(data string) bool {
	if !z.trusted {
		return false
	}
	at := uintptr(unsafe.Pointer(unsafe.StringData(data))) - uintptr(unsafe.Pointer(unsafe.StringData(z.all)))
	return at < uintptr(len(z.all)) && uintptr(len(data)) <= uintptr(len(z.all))-at
}

// Stat is fs.Stat without the reader of a file's data.
func (z *zipFS) Stat(name string) (fs.FileInfo, error) {
	if !fs.ValidPath(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrInvalid}
	}
	i, err := z.find(name)
	if err != nil {
		return nil, err
	}
	if i < 0 || strings.HasSuffix(z.name(i), "/") {
		return dirEntry{z, i}, nil
	}
	// Open fails when the local header is bad.
	if _, err := z.bodyOffset(i); err != nil {
		return nil, err
	}
	return z.header(i).FileInfo(), nil
}

// EmbeddedKind returns what Stat tells of name in a number: 1 for a file, 2
// for a directory and 0 for an error, such as that of a name that is not
// there. The importer asks for several names for each module and needs no more.
func (z *zipFS) EmbeddedKind(name string) int {
	if !fs.ValidPath(name) {
		return 0
	}
	i := -1
	if name != "." {
		if i = z.lookup(name); i < 0 {
			return 0
		}
	}
	if i < 0 || strings.HasSuffix(z.name(i), "/") {
		return 2
	}
	// The local headers of the embedded zips are good (TestZipFSLibrary).
	if !z.trusted {
		if _, err := z.bodyOffset(i); err != nil {
			return 0
		}
	}
	return 1
}

// zipDir is an open directory of a zipFS.
type zipDir struct {
	z      *zipFS
	entry  dirEntry
	name   string
	lo, hi int // the entries of the directory
	next   int
}

func (d *zipDir) Close() error               { return nil }
func (d *zipDir) Stat() (fs.FileInfo, error) { return d.entry, nil }

func (d *zipDir) Read([]byte) (int, error) {
	return 0, &fs.PathError{Op: "read", Path: d.nameForError(), Err: errors.New("is a directory")}
}

// nameForError is the name that archive/zip's directory gives an error: the
// name of its entry without the slash, "./" for the root.
func (d *zipDir) nameForError() string {
	if d.entry.i < 0 {
		return "./"
	}
	return strings.TrimSuffix(d.z.name(d.entry.i), "/")
}

func (d *zipDir) ReadDir(count int) ([]fs.DirEntry, error) {
	n := d.hi - d.next
	if count > 0 && n > count {
		n = count
	}
	if n == 0 {
		if count <= 0 {
			return nil, nil
		}
		return nil, io.EOF
	}
	list := make([]fs.DirEntry, n)
	for k := range list {
		list[k] = d.z.entryInfo(d.next + k).(fs.DirEntry)
	}
	d.next += n
	return list, nil
}

// zipFile is an open file of a zipFS. It reads and checks the data as
// archive/zip's checksumReader does.
type zipFile struct {
	rc    io.ReadCloser
	hash  hash.Hash32
	nread uint64
	h     *zip.FileHeader
	desr  io.Reader // where the data descriptor is, if the file has one
	err   error
}

func (z *zipFS) openFile(i int) (fs.File, error) {
	body, err := z.bodyOffset(i)
	if err != nil {
		return nil, err
	}
	h := z.header(i)
	size := int64(h.CompressedSize64)
	data := io.NewSectionReader(z.r, body, size)
	var rc io.ReadCloser
	if h.Method == zip.Store {
		rc = io.NopCloser(data)
	} else {
		rc = newFlateReader(data)
	}
	f := &zipFile{rc: rc, hash: crc32.NewIEEE(), h: h}
	if h.Flags&zipFlagDescriptor != 0 {
		f.desr = io.NewSectionReader(z.r, body+size, zipDataDescriptorLen)
	}
	return f, nil
}

func (f *zipFile) Stat() (fs.FileInfo, error) { return f.h.FileInfo(), nil }
func (f *zipFile) Close() error               { return f.rc.Close() }

func (f *zipFile) Read(b []byte) (n int, err error) {
	if f.err != nil {
		return 0, f.err
	}
	n, err = f.rc.Read(b)
	f.hash.Write(b[:n])
	f.nread += uint64(n)
	if f.nread > f.h.UncompressedSize64 {
		return 0, zip.ErrFormat
	}
	if err == nil {
		return
	}
	if err == io.EOF {
		if f.nread != f.h.UncompressedSize64 {
			return 0, io.ErrUnexpectedEOF
		}
		if f.desr != nil {
			if err1 := f.readDataDescriptor(); err1 != nil {
				if err1 == io.EOF {
					err = io.ErrUnexpectedEOF
				} else {
					err = err1
				}
			} else if f.hash.Sum32() != f.h.CRC32 {
				err = zip.ErrChecksum
			}
		} else if f.h.CRC32 != 0 && f.hash.Sum32() != f.h.CRC32 {
			// The header's checksum is checked when it seems to be set.
			err = zip.ErrChecksum
		}
	}
	f.err = err
	return
}

// readDataDescriptor reads the descriptor after the data, whose signature
// is optional, and checks its checksum against the central directory's.
func (f *zipFile) readDataDescriptor() error {
	var buf [zipDataDescriptorLen]byte
	if _, err := io.ReadFull(f.desr, buf[:4]); err != nil {
		return err
	}
	off := 0
	if binary.LittleEndian.Uint32(buf[:4]) != zipDataDescriptorSig {
		off += 4
	}
	if _, err := io.ReadFull(f.desr, buf[off:12]); err != nil {
		return err
	}
	if binary.LittleEndian.Uint32(buf[:4]) != f.h.CRC32 {
		return zip.ErrChecksum
	}
	// The sizes that follow are known from the central directory.
	return nil
}

var flateReaders sync.Pool // of io.ReadCloser, flate readers

// pooledFlateReader returns its flate reader to the pool when closed.
type pooledFlateReader struct {
	mu sync.Mutex
	fr io.ReadCloser
}

func newFlateReader(r io.Reader) io.ReadCloser {
	fr, ok := flateReaders.Get().(io.ReadCloser)
	if ok {
		fr.(flate.Resetter).Reset(r, nil)
	} else {
		fr = flate.NewReader(r)
	}
	return &pooledFlateReader{fr: fr}
}

func (r *pooledFlateReader) Read(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.fr == nil {
		return 0, errors.New("Read after Close")
	}
	return r.fr.Read(p)
}

func (r *pooledFlateReader) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	var err error
	if r.fr != nil {
		err = r.fr.Close()
		flateReaders.Put(r.fr)
		r.fr = nil
	}
	return err
}

// OpenZip returns the files of a zip that is in memory for as long as the
// program runs, such as a string of a //go:embed; an interpreter does not copy
// the strs of the bytecode in it that is stored without compression. It is
// exported only for the module that orochi-compile writes, and has no promise
// of compatibility.
func OpenZip(data string) (fs.FS, error) {
	return openZip(strings.NewReader(data), int64(len(data)), data, false)
}

// openZip returns the files of the zip of size bytes at r as an fs.FS, a
// zipFS when the zip is of the form that it answers exactly, and archive/zip's
// reader when it is not. whole and trusted are as in newZipFS.
func openZip(r io.ReaderAt, size int64, whole string, trusted bool) (fs.FS, error) {
	if z, err := newZipFS(r, size, whole, trusted); err == nil {
		return z, nil
	}
	return zip.NewReader(r, size)
}
