//go:build darwin

package removal

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"
)

var protectedDeleteName = regexp.MustCompile(`(?i)password|passwd|secret|token|credential|private|cookie|session|keychain|keystore|wallet|certificate|vault|backup|back[-_ ]?up|database|sqlite|conversation|transcript|history|密钥|密码|凭据|隐私|证书|备份|会话|数据库|(^|[._ -])(auth|keys?|id_rsa|id_ed25519|api[-_ ]?key|env|ssh|gpg|pgp|pem|pfx|p12|crt|cer|jks|kdbx|git|svn|hg|settings|profile|config|cfg|plist|ini|sql|db3?|dump|bak|docx?|xlsx?|pptx?|pdf|pages|numbers|keynote|csv|photoslibrary|kdb)([._ -]|$)`)

func allowedName(name string) bool {
	if name == "" || strings.HasPrefix(name, ".") || strings.HasSuffix(name, "~") || strings.ContainsAny(name, "/\\:") ||
		!utf8.ValidString(name) || strings.ContainsFunc(name, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
		return false
	}
	return !protectedDeleteName.MatchString(name)
}

// Ordinary tool caches are a special case. Do not infer that an arbitrary
// document, source checkout or project manifest is disposable from its parent.
var projectMarker = regexp.MustCompile(`(?i)^(?:readme(?:[._ -].*)?|license(?:[._ -].*)?|dockerfile(?:[.-].*)?|makefile|gemfile|jenkinsfile|head|objects|refs|go\.(?:mod|sum|work)|package(?:-lock)?\.json|pyproject\.toml|cargo\.(?:toml|lock)|requirements.*\.txt|tsconfig.*\.json|src|source|sources|workspace|node_modules|vendor|testdata|documents|notes|drafts?)$`)
var cacheLeaf = regexp.MustCompile(`(?i)^(?:[a-f0-9]{8,128}(?:[-_][a-z0-9]+)?|(?:index|data|cache|payload|blob|chunk|entry|metadata)(?:[-_][a-z0-9]+)?|[a-z0-9][a-z0-9_ .@+-]*\.(?:cache|bin|tmp|part|dat|o|obj|pcm|gch|pyc|pyo|crx|pkg|dmg|whl|deb|rpm|profraw|profdata|class|rlib|body))$`)
var chromeBlock = regexp.MustCompile(`^(index|data_[0-3]|f_[a-f0-9]{6})$`)
var compilerProgram = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,120}(\.test)?$`)

func lowerHex(s string) bool {
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

// The directory entries are unique. Besides cmd/go's two metadata files,
// all 256 two-digit shard names must be present before "db" may be a shard.
// Each metadata file and shard is independently verified during traversal.
func fullGoLayout(names []string) bool {
	if len(names) != 258 || !slices.Contains(names, "README") || !slices.Contains(names, "trim.txt") {
		return false
	}
	for _, name := range names {
		if name != "README" && name != "trim.txt" && !(len(name) == 2 && lowerHex(name)) {
			return false
		}
	}
	return true
}

func compilerOutput(bucket, name string) bool {
	return len(name) == 66 && name[:2] == bucket && (name[64:] == "-d" || name[64:] == "-a") && lowerHex(name[:64])
}

// The only content probe is cmd/go's exact 218-byte generated README.
// Open nonblocking with O_NOFOLLOW_ANY to reject a symlink at any level,
// and verify the opened inode before reading. Retain no text or checksum.
func isToolReadme(dir *os.Root, expected os.FileInfo, device int32) bool {
	const known = "a3262e677c9d569d3fa9da7a2255f4584dc7e81409952ce924e9073a1df48fc7"
	const noFollowAny = 0x20000000
	path := filepath.Join(dir.Name(), "README")
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC|syscall.O_NONBLOCK|noFollowAny, 0)
	if err != nil {
		return false
	}
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	before, err := readMetadata(expected, device, false)
	if err != nil || before.size != 218 || !expected.Mode().IsRegular() {
		return false
	}
	matches := func() bool {
		now, err := f.Stat()
		if err != nil {
			return false
		}
		got, err := readMetadata(now, device, false)
		return err == nil && got == before
	}
	if !matches() {
		return false
	}
	var text [218]byte
	defer clear(text[:])
	if _, err := io.ReadFull(f, text[:]); err != nil || !matches() {
		return false
	}
	digest := sha256.Sum256(text[:])
	return hex.EncodeToString(digest[:]) == known
}

func (w *walker) cacheChild(dir *os.Root, name string, depth int, info os.FileInfo) bool {
	if !w.cache || depth == 0 {
		return true
	}
	if w.chrome {
		return depth == 1 && info.Mode().IsRegular() && info.Mode().Perm()&0111 == 0 && chromeBlock.MatchString(name)
	}
	if w.sharded {
		switch depth {
		case 1:
			if len(name) == 2 {
				return info.IsDir()
			}
			if !info.Mode().IsRegular() {
				return false
			}
		case 3:
			// cmd/go PutExecutable uses a -d directory with exactly one
			// executable. Never grant the generic cache leaf exception here.
			mode := info.Mode().Perm()
			return info.Mode().IsRegular() && info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) == 0 &&
				(mode == 0755 || mode == 0750 || mode == 0700) && info.Size() >= 1_000_000 &&
				compilerProgram.MatchString(name) && !projectMarker.MatchString(name)
		default:
			return false
		}
	}
	if w.goBuild && depth == 1 && info.Mode().IsRegular() {
		// cmd/go creates README and trim.txt itself. Restrict these metadata
		// exceptions to the exact root and the expected cache layout.
		switch name {
		case "README":
			if info.Size() != 218 {
				return false
			}
			for _, d := range []string{"00", "7f", "ff"} {
				fi, err := dir.Lstat(d)
				if err != nil || !fi.IsDir() {
					return false
				}
			}
			trim, err := dir.Lstat("trim.txt")
			return err == nil && trim.Mode().IsRegular() && trim.Size() <= 32 && isToolReadme(dir, info, w.device)
		case "trim.txt":
			return info.Size() <= 32
		}
	}
	if projectMarker.MatchString(name) {
		return false
	}
	if info.IsDir() {
		return true
	}
	if w.trivy && depth == 1 && (name == "trivy.db" || name == "metadata.json") {
		return true
	}
	return cacheLeaf.MatchString(name)
}
