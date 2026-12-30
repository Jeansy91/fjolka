package db

// Numbers of the PostgreSQL advisory locks. A running older version may hold
// them during an update, so the values must not change.
//
// Postgres keeps two key spaces apart: the single bigint of
// pg_advisory_lock($1) and the two ints of pg_advisory_xact_lock(class, id).
// MigrationLock is in the first one, the *Class constants in the second.

// MigrationLock keeps concurrent instances from migrating at the same time
// (bigint key space, "fjolka" in ASCII).
const MigrationLock int64 = 0x666a6f6c6b61

// Lock classes of the two-int key space; the second number is the user ID
// unless said otherwise.
const (
	// RequestLockClass serialises a person's requests, for the quota.
	RequestLockClass int32 = 13
	// MixLockClass serialises the writing of a person's daily mixes.
	MixLockClass int32 = 7771
	// ThemeLockClass serialises the writing of a person's theme playlists.
	ThemeLockClass int32 = 7772
	// PlayLockClass serialises a person's play reports.
	PlayLockClass int32 = 7773
	// ArtistNamesLockClass (second number 0) keeps the merging of artist
	// names apart: exclusive while merging, shared while the scanner writes.
	ArtistNamesLockClass int32 = 7774
)
