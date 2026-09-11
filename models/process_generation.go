package models

// MaxPersistedProcessGeneration is the largest process generation that fits
// in SQLite's signed INTEGER representation. Runtime allocators must stop at
// this boundary before starting a process whose identity cannot be persisted.
const MaxPersistedProcessGeneration uint64 = 1<<63 - 1
