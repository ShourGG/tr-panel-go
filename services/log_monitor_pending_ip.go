package services

import (
	"log"
	"strings"
	"time"
)

// Join addresses (L2): a join line of vanilla, tModLoader and plain TShock
// carries no address, so the monitor matches it against the sockets the
// server announced with "正在连接" / "is connecting". Several sockets can be
// waiting at once: a player still typing a password, a port scanner, a
// status pinger, a client that is still loading, or sockets an attacker
// holds open on purpose. The joiner's own socket is one of them, but nothing
// on the console says which. The monitor therefore never guesses:
//
//   - one waiting socket from a Whole line, or several that all come from
//     the same address (and at least one from a Whole line), give the join
//     that address;
//   - otherwise the join gets "" and an ipAmbiguity remembers its candidate
//     sockets. Later exact evidence (the lost-connection line of a socket
//     that never joined, the joins of the other candidates, TShock's address
//     line) removes candidates, and the address is written to the session as
//     soon as the remaining candidates agree.
//
// A reused endpoint is not such evidence. It proves that the older socket
// with that endpoint has closed, but an open session in the panel does not
// prove its player is still connected: the player's leave may have been
// parked (Uncertain), and then the closed socket is exactly the player's own.
// So a reused endpoint only drops the older pending entry, as before, and
// marks the older candidates with that endpoint as superseded, so a later
// lost-connection line of the new socket does not remove them either.
//
// Every rule rests on the joiner's own socket being among the candidates.
// That fails only when the joiner took longer than
// pendingPlayerConnectionMaxAge to join or when the count limit evicted the
// joiner's entry; after an eviction every join is left without an address
// for pendingPlayerConnectionMaxAge (the eviction guard).
//
// The age bound is an accepted residual on servers that print no line when a
// socket closes before joining (Terraria before 1.4.6), and a player can
// drive it: a socket held at the password prompt for longer than the age
// bound is forgotten while it is still open. If it then joins while another
// player's socket is the only one waiting, it takes that address; and if
// the player opens a new socket before the other player's join line, that
// join is left with the new socket and takes the attacker's address. Old
// sockets cannot be kept as candidates instead: without close lines, every
// port scanner would then leave every later join without an address.

// roomIPAmbiguityLimit bounds the unresolved join addresses kept per room;
// the oldest is forgotten first, which only leaves its session at "".
const roomIPAmbiguityLimit = 32

// ipCandidate is one waiting socket that may be a join's own.
type ipCandidate struct {
	endpoint  string
	ip        string
	uncertain bool
	// superseded is set when a later socket was announced with the same
	// endpoint: a lost-connection line for that endpoint is then about the
	// later socket, not this one.
	superseded bool
}

// ipAmbiguity is a join whose address the waiting sockets did not prove.
// candidates is keyed by pendingPlayerConnection.id and always holds the
// joiner's own socket; candidates are only removed by exact evidence that
// they are not it.
type ipAmbiguity struct {
	sessionID  int
	playerID   int
	playerName string
	candidates map[uint64]ipCandidate
	// knownIP is the address already written to the session ("" while the
	// candidates disagree).
	knownIP string
	// sessionOpen is true until the monitor applies the session's leave.
	sessionOpen bool
}

// ipResolution is an address that later evidence proved for a session.
type ipResolution struct {
	sessionID  int
	playerID   int
	playerName string
	ip         string
}

// joinAddress is what the pending connections say about a join line that
// carries no address: ip is its address ("" when unknown), and candidates,
// when not nil, are the sockets that may be its own, to be remembered with
// the join's session (see recordIPAmbiguity).
type joinAddress struct {
	ip         string
	candidates map[uint64]ipCandidate
}

// roomPlayerEvidence is the per-room evidence that outlives single lines:
// parked joins and leaves and unresolved join addresses. It is cleared with
// the room's pending connections (generation change, room stopped or
// deleted).
type roomPlayerEvidence struct {
	parkedJoins  map[string]time.Time
	parkedLeaves map[string]time.Time
	ambiguities  []*ipAmbiguity
	// evictionGuardUntil is set when the count limit evicted a pending
	// connection that had not expired. Until then a join's own socket may be
	// missing from the pending connections, so no join gets an address from
	// them.
	evictionGuardUntil time.Time
}

// roomEvidenceLocked returns the room's evidence, creating it. m.mu must be
// held.
func (m *LogMonitor) roomEvidenceLocked(roomID int) *roomPlayerEvidence {
	if m.roomEvidence == nil {
		m.roomEvidence = make(map[int]*roomPlayerEvidence)
	}
	evidence := m.roomEvidence[roomID]
	if evidence == nil {
		evidence = &roomPlayerEvidence{}
		m.roomEvidence[roomID] = evidence
	}
	return evidence
}

func (m *LogMonitor) enqueuePendingConnection(roomID int, endpoint, ipAddress string, seenAt time.Time) {
	m.addPendingConnection(roomID, endpoint, ipAddress, seenAt, false)
}

// addPendingConnection records a socket the server announced. A Whole
// announcement also proves that every older socket with the same endpoint
// has closed (a TCP endpoint is unique while it is connected), so such a
// pending entry is dropped. That says nothing about which join an older
// socket belonged to (see the package comment above), so the candidates of
// joins are kept; they are only marked superseded. An uncertain announcement
// adds an entry and marks the candidates superseded as well: if it is real,
// a later lost-connection line for the endpoint is about it.
func (m *LogMonitor) addPendingConnection(roomID int, endpoint, ipAddress string, seenAt time.Time, uncertain bool) {
	m.mu.Lock()
	pending := prunePendingPlayerConnections(m.pendingPlayerIPs[roomID], seenAt)
	evidence := m.roomEvidenceLocked(roomID)
	if !uncertain {
		pending = removePendingEndpoint(pending, endpoint)
	}
	evidence.supersedeEndpoint(endpoint)
	m.nextPendingConnectionID++
	pending = append(pending, pendingPlayerConnection{
		id:        m.nextPendingConnectionID,
		endpoint:  endpoint,
		ip:        strings.TrimSpace(ipAddress),
		seenAt:    seenAt,
		uncertain: uncertain,
	})
	if len(pending) > pendingPlayerConnectionLimit {
		// Every entry left after pruning is younger than the age limit, so
		// the evicted one may still be the socket of a player about to join.
		// That holds for an uncertain entry as well: a real connection line
		// printed right after a long chat is Uncertain, and without it the
		// join could see a lone Whole entry, or uncertain entries an attacker
		// gave one address, and take a wrong address. So uncertain entries
		// share the limit and the guard; injecting them costs one chat each
		// (a call yields at most one Uncertain line) and can only leave joins
		// without an address.
		pending = append([]pendingPlayerConnection(nil), pending[len(pending)-pendingPlayerConnectionLimit:]...)
		evidence.evictionGuardUntil = seenAt.Add(pendingPlayerConnectionMaxAge)
	}
	m.storePendingPlayerConnections(roomID, pending)
	m.mu.Unlock()
}

// closePendingConnection applies a Whole lost-connection line. Terraria
// prints it only for a socket that never joined, so the socket is not the
// own one of any player who is still online: it is dropped from the pending
// connections and from the candidates of joins whose session is open. A
// joined player's socket closes with the player's leave line instead, so
// the candidates of closed sessions are kept.
func (m *LogMonitor) closePendingConnection(roomID int, endpoint string, at time.Time) {
	m.mu.Lock()
	pending := removePendingEndpoint(prunePendingPlayerConnections(m.pendingPlayerIPs[roomID], at), endpoint)
	var resolved []ipResolution
	if evidence := m.roomEvidence[roomID]; evidence != nil && evidence.eliminateClosedEndpoint(endpoint) {
		resolved = evidence.propagate(&pending)
	}
	m.storePendingPlayerConnections(roomID, pending)
	m.mu.Unlock()
	m.applyIPResolutions(roomID, resolved)
}

// dropPendingEndpoint applies a Whole boot line: the socket is gone, so its
// pending entries are dropped. Nothing else is inferred, because a kick
// names the endpoint of a player who has joined.
func (m *LogMonitor) dropPendingEndpoint(roomID int, endpoint string, at time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pending := prunePendingPlayerConnections(m.pendingPlayerIPs[roomID], at)
	m.storePendingPlayerConnections(roomID, removePendingEndpoint(pending, endpoint))
}

// takeJoinAddress looks up the address of a Whole join line that carries no
// address. A single waiting socket from a Whole line is the joiner's own and
// is used up; it is also not the own socket of any earlier join, which may
// resolve those. Several waiting sockets are left pending, and the caller
// records them as the join's candidates.
func (m *LogMonitor) takeJoinAddress(roomID int, joinedAt time.Time) (joinAddress, []ipResolution) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pending := prunePendingPlayerConnections(m.pendingPlayerIPs[roomID], joinedAt)
	evidence := m.roomEvidenceLocked(roomID)
	defer func() { m.storePendingPlayerConnections(roomID, pending) }()
	if !evidence.evictionGuardUntil.IsZero() && !joinedAt.After(evidence.evictionGuardUntil) {
		log.Printf("[WARN] 房间 %d 待连接记录超过 %d 条后有未过期记录被挤出，本次加入不分配 IP", roomID, pendingPlayerConnectionLimit)
		return joinAddress{}, nil
	}
	if len(pending) == 0 {
		return joinAddress{}, nil
	}
	if len(pending) == 1 && !pending[0].uncertain {
		own := pending[0]
		pending = nil
		return joinAddress{ip: own.ip}, evidence.consumeCandidate(own.id, &pending)
	}
	candidates := make(map[uint64]ipCandidate, len(pending))
	for _, entry := range pending {
		candidates[entry.id] = ipCandidate{endpoint: entry.endpoint, ip: entry.ip, uncertain: entry.uncertain}
	}
	address := joinAddress{candidates: candidates}
	if ip, agreed := candidatesAgreeOnIP(candidates); agreed {
		address.ip = ip
	}
	return address, nil
}

// recordIPAmbiguity remembers the candidate sockets of a join's session and
// applies what the evidence already proves.
func (m *LogMonitor) recordIPAmbiguity(roomID, sessionID, playerID int, playerName string, address joinAddress) []ipResolution {
	m.mu.Lock()
	defer m.mu.Unlock()
	evidence := m.roomEvidenceLocked(roomID)
	evidence.ambiguities = append(evidence.ambiguities, &ipAmbiguity{
		sessionID:   sessionID,
		playerID:    playerID,
		playerName:  playerName,
		candidates:  address.candidates,
		knownIP:     address.ip,
		sessionOpen: true,
	})
	if len(evidence.ambiguities) > roomIPAmbiguityLimit {
		evidence.ambiguities = append([]*ipAmbiguity(nil), evidence.ambiguities[len(evidence.ambiguities)-roomIPAmbiguityLimit:]...)
	}
	pending := m.pendingPlayerIPs[roomID]
	resolved := evidence.propagate(&pending)
	m.storePendingPlayerConnections(roomID, pending)
	return resolved
}

// restrictIPAmbiguity applies TShock's address line to the candidates of
// the join's session: only sockets from that address remain, and the
// session's address is that address. It reports whether the session had
// candidates from that address. When exactly one remains it is the joiner's
// own and is used up.
func (m *LogMonitor) restrictIPAmbiguity(roomID, sessionID int, ipAddress string) (bool, []ipResolution) {
	if sessionID <= 0 {
		return false, nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	evidence := m.roomEvidence[roomID]
	if evidence == nil {
		return false, nil
	}
	for index, ambiguity := range evidence.ambiguities {
		if ambiguity.sessionID != sessionID {
			continue
		}
		for id, candidate := range ambiguity.candidates {
			if candidate.ip != ipAddress {
				delete(ambiguity.candidates, id)
			}
		}
		pending := m.pendingPlayerIPs[roomID]
		var resolved []ipResolution
		switch len(ambiguity.candidates) {
		case 0:
			evidence.removeAmbiguity(index)
			return false, nil
		case 1:
			for id := range ambiguity.candidates {
				evidence.removeAmbiguity(index)
				resolved = evidence.consumeCandidate(id, &pending)
			}
		default:
			ambiguity.knownIP = ipAddress
			resolved = evidence.propagate(&pending)
		}
		m.storePendingPlayerConnections(roomID, pending)
		return true, resolved
	}
	return false, nil
}

// markIPAmbiguitySessionClosed records that the session's leave was applied.
func (m *LogMonitor) markIPAmbiguitySessionClosed(roomID, sessionID int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if evidence := m.roomEvidence[roomID]; evidence != nil {
		for _, ambiguity := range evidence.ambiguities {
			if ambiguity.sessionID == sessionID {
				ambiguity.sessionOpen = false
			}
		}
	}
}

// eliminateClosedEndpoint applies the lost-connection line of a socket that
// never joined: the latest socket announced with this endpoint is no join's
// own, so it is removed from the candidates of joins whose session is still
// open. Older sockets with the endpoint (superseded) are kept. It reports
// whether any candidate was removed.
func (evidence *roomPlayerEvidence) eliminateClosedEndpoint(endpoint string) bool {
	removed := false
	for _, ambiguity := range evidence.ambiguities {
		if !ambiguity.sessionOpen {
			continue
		}
		for id, candidate := range ambiguity.candidates {
			if candidate.endpoint == endpoint && !candidate.superseded {
				delete(ambiguity.candidates, id)
				removed = true
			}
		}
	}
	return removed
}

// supersedeEndpoint records that a new socket was announced with this
// endpoint, so the older candidates with it are no longer the socket a
// lost-connection line for the endpoint is about.
func (evidence *roomPlayerEvidence) supersedeEndpoint(endpoint string) {
	for _, ambiguity := range evidence.ambiguities {
		for id, candidate := range ambiguity.candidates {
			if candidate.endpoint == endpoint && !candidate.superseded {
				candidate.superseded = true
				ambiguity.candidates[id] = candidate
			}
		}
	}
}

// consumeCandidate records that the socket id is the own socket of a join:
// it leaves the pending connections and is no candidate of any other join.
func (evidence *roomPlayerEvidence) consumeCandidate(id uint64, pending *[]pendingPlayerConnection) []ipResolution {
	*pending = removePendingConnectionID(*pending, id)
	for _, ambiguity := range evidence.ambiguities {
		delete(ambiguity.candidates, id)
	}
	return evidence.propagate(pending)
}

func (evidence *roomPlayerEvidence) removeAmbiguity(index int) {
	evidence.ambiguities = append(evidence.ambiguities[:index], evidence.ambiguities[index+1:]...)
}

// propagate applies what the candidate sets prove, until nothing changes:
//   - a join without candidates left keeps its address as it is;
//   - candidates that all come from one address (one of them from a Whole
//     line) prove that address, which is written to the session;
//   - a single candidate from a Whole line is the joiner's own socket: it is
//     used up and removed from every other join's candidates;
//   - saturation: when the joins' candidates hold as many sockets as there
//     are joins, every one of those sockets is some join's own, so none of
//     them may go to a later join.
func (evidence *roomPlayerEvidence) propagate(pending *[]pendingPlayerConnection) []ipResolution {
	var resolved []ipResolution
	for changed := true; changed; {
		changed = false
		for index := 0; index < len(evidence.ambiguities); index++ {
			ambiguity := evidence.ambiguities[index]
			if len(ambiguity.candidates) == 0 {
				evidence.removeAmbiguity(index)
				index--
				changed = true
				continue
			}
			if ip, agreed := candidatesAgreeOnIP(ambiguity.candidates); agreed && ip != "" && ip != ambiguity.knownIP {
				ambiguity.knownIP = ip
				resolved = append(resolved, ipResolution{
					sessionID:  ambiguity.sessionID,
					playerID:   ambiguity.playerID,
					playerName: ambiguity.playerName,
					ip:         ip,
				})
			}
			if len(ambiguity.candidates) != 1 {
				continue
			}
			for id, candidate := range ambiguity.candidates {
				if candidate.uncertain {
					continue
				}
				evidence.removeAmbiguity(index)
				index--
				*pending = removePendingConnectionID(*pending, id)
				for _, other := range evidence.ambiguities {
					delete(other.candidates, id)
				}
				changed = true
			}
		}
	}
	if len(evidence.ambiguities) > 0 && len(*pending) > 0 {
		pendingIDs := make(map[uint64]struct{}, len(*pending))
		for _, entry := range *pending {
			pendingIDs[entry.id] = struct{}{}
		}
		owned := make(map[uint64]struct{})
		activeCount := 0
		for _, ambiguity := range evidence.ambiguities {
			touchesPending := false
			for id := range ambiguity.candidates {
				if _, ok := pendingIDs[id]; ok {
					touchesPending = true
					break
				}
			}
			if !touchesPending {
				continue
			}
			activeCount++
			for id := range ambiguity.candidates {
				owned[id] = struct{}{}
			}
		}
		if activeCount > 0 && len(owned) == activeCount {
			kept := (*pending)[:0:0]
			for _, entry := range *pending {
				if _, isOwned := owned[entry.id]; !isOwned {
					kept = append(kept, entry)
				}
			}
			*pending = kept
		}
	}
	return resolved
}

// candidatesAgreeOnIP reports the address all candidates share, provided at
// least one of them comes from a Whole line.
func candidatesAgreeOnIP(candidates map[uint64]ipCandidate) (string, bool) {
	ip, first, certain := "", true, false
	for _, candidate := range candidates {
		if first {
			ip, first = candidate.ip, false
		} else if candidate.ip != ip {
			return "", false
		}
		certain = certain || !candidate.uncertain
	}
	return ip, !first && certain
}

// applyIPResolutions writes addresses that later evidence proved. The
// player's own address is only updated when the session is the player's
// newest, so an older stay never overwrites a newer address; "" is never
// written.
func (m *LogMonitor) applyIPResolutions(roomID int, resolved []ipResolution) {
	for _, resolution := range resolved {
		if resolution.ip == "" || resolution.sessionID <= 0 {
			continue
		}
		if _, err := m.db.Exec(`UPDATE player_sessions SET ip_address = ? WHERE id = ?`, resolution.ip, resolution.sessionID); err != nil {
			log.Printf("Failed to update session address: %v", err)
			continue
		}
		if _, err := m.db.Exec(`
			UPDATE players SET ip = ?
			WHERE id = ? AND NOT EXISTS (
				SELECT 1 FROM player_sessions newer WHERE newer.player_id = players.id AND newer.id > ?
			)
		`, resolution.ip, resolution.playerID, resolution.sessionID); err != nil {
			log.Printf("Failed to update player address: %v", err)
		}
		log.Printf("[INFO] 房间 %d 玩家 %s 的会话 %d 由后续连接证据确定 IP 为 %s", roomID, resolution.playerName, resolution.sessionID, resolution.ip)
	}
}

// dropPendingConnection removes the oldest pending connection that matches,
// for a socket that joined without taking its entry, and reports whether
// there was one.
func (m *LogMonitor) dropPendingConnection(roomID int, at time.Time, matches func(pendingPlayerConnection) bool) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	pending := prunePendingPlayerConnections(m.pendingPlayerIPs[roomID], at)
	kept := removePendingPlayerConnection(pending, matches)
	m.storePendingPlayerConnections(roomID, kept)
	return len(kept) != len(pending)
}

// storePendingPlayerConnections must be called with m.mu held.
func (m *LogMonitor) storePendingPlayerConnections(roomID int, pending []pendingPlayerConnection) {
	if len(pending) == 0 {
		delete(m.pendingPlayerIPs, roomID)
		return
	}
	m.pendingPlayerIPs[roomID] = pending
}

func prunePendingPlayerConnections(pending []pendingPlayerConnection, at time.Time) []pendingPlayerConnection {
	for len(pending) > 0 && at.Sub(pending[0].seenAt) > pendingPlayerConnectionMaxAge {
		pending = pending[1:]
	}
	return pending
}

func removePendingPlayerConnection(pending []pendingPlayerConnection, matches func(pendingPlayerConnection) bool) []pendingPlayerConnection {
	for index, entry := range pending {
		if matches(entry) {
			kept := make([]pendingPlayerConnection, 0, len(pending)-1)
			kept = append(kept, pending[:index]...)
			return append(kept, pending[index+1:]...)
		}
	}
	return pending
}

// removePendingEndpoint drops every entry for the endpoint.
func removePendingEndpoint(pending []pendingPlayerConnection, endpoint string) []pendingPlayerConnection {
	return filterPendingConnections(pending, func(entry pendingPlayerConnection) bool { return entry.endpoint != endpoint })
}

func removePendingConnectionID(pending []pendingPlayerConnection, id uint64) []pendingPlayerConnection {
	return filterPendingConnections(pending, func(entry pendingPlayerConnection) bool { return entry.id != id })
}

// filterPendingConnections returns the entries keep accepts. The result
// never shares its backing array with the input.
func filterPendingConnections(pending []pendingPlayerConnection, keep func(pendingPlayerConnection) bool) []pendingPlayerConnection {
	var kept []pendingPlayerConnection
	for _, entry := range pending {
		if keep(entry) {
			kept = append(kept, entry)
		}
	}
	return kept
}
