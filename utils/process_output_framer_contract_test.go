package utils

import (
	"bytes"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

type framedTestLine struct {
	class   OutputLineClass
	content string
}

func (line framedTestLine) String() string {
	return line.class.String() + " " + strings.ReplaceAll(line.content, "\n", `\n`)
}

func whole(content string) framedTestLine     { return framedTestLine{OutputLineWhole, content} }
func part(content string) framedTestLine      { return framedTestLine{OutputLinePart, content} }
func uncertain(content string) framedTestLine { return framedTestLine{OutputLineUncertain, content} }

// frameTestPackets feeds packets (one read each) and then EOF through a
// framer with the given policy.
func frameTestPackets(policy outputFramerPolicy, packets ...string) ([]framedTestLine, *outputFramer) {
	var lines []framedTestLine
	framer := newOutputFramer(policy, func(line framedOutputLine) {
		lines = append(lines, framedTestLine{class: line.class, content: string(line.content)})
	})
	at := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	for _, packet := range packets {
		framer.packet([]byte(packet), at)
	}
	framer.eof(at)
	return lines, framer
}

func assertFramedLines(t *testing.T, got []framedTestLine, want ...framedTestLine) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("lines=%v, want %v", got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("line %d=%v, want %v (all lines %v)", index, got[index], want[index], got)
		}
	}
}

func vanillaStdoutPolicy() outputFramerPolicy { return outputFramerPolicyFor("vanilla", "STDOUT") }

func TestOutputLineClassificationRules(t *testing.T) {
	for _, testCase := range []struct {
		start, end newlineKind
		want       OutputLineClass
	}{
		{nlTerminal, nlTerminal, OutputLineWhole},
		// A real event line is one short write, so a line whose newline
		// ended a full write is never one.
		{nlTerminal, nlUncertain, OutputLinePart},
		{nlUncertain, nlTerminal, OutputLineUncertain},
		{nlUncertain, nlUncertain, OutputLinePart},
		{nlEmbedded, nlTerminal, OutputLinePart},
		{nlTerminal, nlEmbedded, OutputLinePart},
		{nlEmbedded, nlUncertain, OutputLinePart},
		{nlUncertain, nlEmbedded, OutputLinePart},
		{nlEmbedded, nlEmbedded, OutputLinePart},
	} {
		if got := classifyOutputLine(testCase.start, testCase.end); got != testCase.want {
			t.Fatalf("classify(%d, %d)=%s, want %s", testCase.start, testCase.end, got, testCase.want)
		}
	}
	for class, prefix := range map[OutputLineClass]string{
		OutputLineWhole:     "[STDOUT] ",
		OutputLinePart:      "[STDOUT+] ",
		OutputLineUncertain: "[STDOUT?] ",
	} {
		if got := roomLogLinePrefix("STDOUT", class); got != prefix {
			t.Fatalf("prefix of %s=%q, want %q", class, got, prefix)
		}
	}
	if got := roomLogLinePrefix("STDERR", OutputLinePart); got != "[STDERR+] " {
		t.Fatalf("stderr part prefix=%q", got)
	}
}

// F1/F2/F9: one call that prints several lines makes all of them Part,
// including the head line in front of the first newline. A call with one
// line is Whole.
func TestFramerMarksEveryLineOfAMultiLineWriteAsPart(t *testing.T) {
	lines, _ := frameTestPackets(vanillaStdoutPolicy(), "<bob> hi\nzed已加入。\n")
	assertFramedLines(t, lines, part("<bob> hi"), part("zed已加入。"))

	lines, _ = frameTestPackets(vanillaStdoutPolicy(), "zed已加入。\n")
	assertFramedLines(t, lines, whole("zed已加入。"))

	lines, _ = frameTestPackets(vanillaStdoutPolicy(), "x\nalice has left.\n")
	assertFramedLines(t, lines, part("x"), part("alice has left."))

	lines, _ = frameTestPackets(vanillaStdoutPolicy(), "alice has left.\nx\n")
	assertFramedLines(t, lines, part("alice has left."), part("x"))

	// A later real event in its own write is Whole again.
	lines, _ = frameTestPackets(vanillaStdoutPolicy(), "<bob> hi\nzed已加入。\n", "alice已离开。\n")
	assertFramedLines(t, lines, part("<bob> hi"), part("zed已加入。"), whole("alice已离开。"))
}

// F3/F4: a newline at the end of a full write may be a flush in the middle of
// a call. The line in front of it is Part (a real event line never fills a
// write) and the line after it, if it ends a short write, is Uncertain.
func TestFramerMarksLinesAroundAFullWriteAsUncertain(t *testing.T) {
	mono := func(fullUnits int) outputFramerPolicy {
		policy := vanillaStdoutPolicy()
		policy.fullUnits = fullUnits
		return policy
	}
	for _, fullUnits := range []int{1022, 254} {
		padded := "<bob> " + strings.Repeat("A", 1017) + "\n" // 1024 UTF-16 units
		lines, _ := frameTestPackets(mono(fullUnits), padded, "zed已加入。\n")
		assertFramedLines(t, lines, part(strings.TrimSuffix(padded, "\n")), uncertain("zed已加入。"))
	}

	for _, testCase := range []struct {
		padding        int
		wantChat, want OutputLineClass
	}{
		{249, OutputLinePart, OutputLineUncertain}, // 256 units: a whole .NET buffer
		{248, OutputLinePart, OutputLineUncertain}, // 255 units
		{240, OutputLineWhole, OutputLineWhole},    // 247 units
	} {
		padded := "<bob> " + strings.Repeat("A", testCase.padding) + "\n"
		lines, _ := frameTestPackets(outputFramerPolicyFor("tmodloader", "STDOUT"), padded, "zed已加入。\n")
		assertFramedLines(t, lines,
			framedTestLine{testCase.wantChat, strings.TrimSuffix(padded, "\n")},
			framedTestLine{testCase.want, "zed已加入。"})
	}
}

// One call written as several full writes, each ending in a newline, yields
// at most one Uncertain line: the last one, which ends the call's final
// short write. Padding a chat so that every full write carries a forged
// event (TrimSpace removes the padding) parks one event per chat, not one
// per write.
func TestFramerGivesOneCallAtMostOneUncertainLine(t *testing.T) {
	const units = 256
	chunk := func(sentence string) string {
		return sentence + strings.Repeat(" ", units-utf8.RuneCountInString(sentence)-1) + "\n"
	}
	call := chunk("<mallory> "+strings.Repeat("A", 100)) + chunk("alice已离开。") + chunk("bob已离开。") + chunk("zed已加入。") + "carol已离开。\n"
	var writes []string
	for runes := []rune(call); len(runes) > 0; {
		size := units
		if size > len(runes) {
			size = len(runes)
		}
		writes = append(writes, string(runes[:size]))
		runes = runes[size:]
	}
	if len(writes) != 5 {
		t.Fatalf("fixture has %d writes, want 4 full ones and a short one", len(writes))
	}
	lines, _ := frameTestPackets(outputFramerPolicyFor("tmodloader", "STDOUT"), append(writes, "dave已加入。\n")...)
	var uncertainLines []string
	for _, line := range lines {
		if line.class == OutputLineUncertain {
			uncertainLines = append(uncertainLines, strings.TrimSpace(line.content))
		}
		if line.class == OutputLineWhole && line.content != "dave已加入。" {
			t.Fatalf("line %v of the call is Whole", line)
		}
	}
	if len(uncertainLines) != 1 || uncertainLines[0] != "carol已离开。" {
		t.Fatalf("Uncertain lines=%q, want only the call's last line (all lines %v)", uncertainLines, lines)
	}
	if last := lines[len(lines)-1]; last != whole("dave已加入。") {
		t.Fatalf("line after the call=%v, want Whole", last)
	}
}

// F5/F6/F7/F8: the console prompt is dropped only when it is its own 2-byte
// write at a line start.
func TestFramerDropsOnlyAWholePromptWriteAtALineStart(t *testing.T) {
	lines, _ := frameTestPackets(vanillaStdoutPolicy(), ": ", "Carol has joined.\n")
	assertFramedLines(t, lines, whole("Carol has joined."))

	noPrompt := vanillaStdoutPolicy()
	noPrompt.dropPrompt = false
	lines, _ = frameTestPackets(noPrompt, ": ", "Carol has joined.\n")
	assertFramedLines(t, lines, whole(": Carol has joined."))

	lines, _ = frameTestPackets(vanillaStdoutPolicy(), ": ", ": ", "x\n")
	assertFramedLines(t, lines, whole("x"))

	// A player named ": alice": the prompt-like text is part of the write.
	lines, _ = frameTestPackets(vanillaStdoutPolicy(), ": alice已加入。\n")
	assertFramedLines(t, lines, whole(": alice已加入。"))

	// A prompt in the middle of a line is content.
	lines, _ = frameTestPackets(vanillaStdoutPolicy(), "abc", ": ", "\n")
	assertFramedLines(t, lines, whole("abc: "))

	// The prompt is a whole call, so the call in front of it has ended.
	full := "<bob> " + strings.Repeat("A", 1020) + "\n"
	lines, _ = frameTestPackets(vanillaStdoutPolicy(), full, ": ", "Carol has joined.\n")
	assertFramedLines(t, lines, part(strings.TrimSuffix(full, "\n")), whole("Carol has joined."))

	// Every server type the panel runs drops it, TShock included.
	lines, _ = frameTestPackets(outputFramerPolicyFor("tshock", "STDOUT"), ": ", "kickme has left.", "\n")
	assertFramedLines(t, lines, whole("kickme has left."))
	if outputFramerPolicyFor("", "STDOUT").dropPrompt {
		t.Fatal("an unknown server type drops the prompt")
	}
}

// F10/F11: fullness counts UTF-16 units; an astral character counts two,
// and a write that is not valid UTF-8 is full.
func TestFramerCountsUTF16UnitsForFullness(t *testing.T) {
	dotnet := outputFramerPolicyFor("tmodloader", "STDOUT")
	lines, _ := frameTestPackets(dotnet, strings.Repeat("中", 300)+"\n", "zed已加入。\n")
	assertFramedLines(t, lines, part(strings.Repeat("中", 300)), uncertain("zed已加入。"))

	// Vanilla uses Mono's 1024-unit buffer (Tu = 1022), so a 300-char chat
	// stays Whole and leaves the next real event Whole.
	lines, _ = frameTestPackets(vanillaStdoutPolicy(), strings.Repeat("中", 300)+"\n", "zed已加入。\n")
	assertFramedLines(t, lines, whole(strings.Repeat("中", 300)), whole("zed已加入。"))
	lines, _ = frameTestPackets(vanillaStdoutPolicy(), strings.Repeat("中", 1021)+"\n", "zed已加入。\n")
	assertFramedLines(t, lines, part(strings.Repeat("中", 1021)), uncertain("zed已加入。"))

	if got := utf16Units([]byte("a中😀")); got != 4 {
		t.Fatalf("utf16Units=%d, want 4", got)
	}
	for _, testCase := range []struct {
		packet string
		full   bool
	}{
		{strings.Repeat("A", 253) + "😀\n", true}, // 256 units
		{strings.Repeat("A", 251) + "😀\n", true}, // 254 units, 253 runes
		{strings.Repeat("A", 252) + "\n", false}, // 253 units
		{"abc\xff\n", true},                      // invalid UTF-8
	} {
		lines, _ := frameTestPackets(dotnet, testCase.packet, "zed已加入。\n")
		want := []framedTestLine{whole(strings.TrimSuffix(testCase.packet, "\n")), whole("zed已加入。")}
		if testCase.full {
			want = []framedTestLine{part(strings.TrimSuffix(testCase.packet, "\n")), uncertain("zed已加入。")}
		}
		assertFramedLines(t, lines, want...)
	}
}

// F12: a read longer than one packet means packet framing is not in effect.
// Every later line is Uncertain and the stream is untrusted.
func TestFramerTripwireDegradesTheStream(t *testing.T) {
	merged := strings.Repeat("A", 4000) + "\nzed已加入。\n" + strings.Repeat("B", 980) + "\n"
	if len(merged) <= outputPacketMax {
		t.Fatalf("fixture is only %d bytes", len(merged))
	}
	var observed int
	var lines []framedTestLine
	framer := newOutputFramer(vanillaStdoutPolicy(), func(line framedOutputLine) {
		lines = append(lines, framedTestLine{line.class, string(line.content)})
	})
	framer.observe = func(*outputFramer) { observed++ }
	at := time.Now()
	framer.packet([]byte(merged), at)
	framer.packet([]byte(": "), at)
	framer.packet([]byte("alice已离开。\n"), at)
	framer.packet([]byte("正在侦听端口7777\n"), at)
	framer.eof(at)
	// Like the legacy byte-stream reader, a degraded stream drops one
	// leading prompt per line, which a merged read may have put in front of
	// the next line.
	assertFramedLines(t, lines,
		uncertain(strings.Repeat("A", 4000)), uncertain("zed已加入。"), uncertain(strings.Repeat("B", 980)),
		uncertain("alice已离开。"), uncertain("正在侦听端口7777"))
	lines, _ = frameTestPackets(vanillaStdoutPolicy(), merged, ": kickme已离开。\n", ": : x\n", "a: b\n")
	assertFramedLines(t, lines[3:], uncertain("kickme已离开。"), uncertain(": x"), uncertain("a: b"))
	if !framer.degraded || framer.trust() != CaptureTrustUntrusted {
		t.Fatalf("degraded=%v trust=%s, want a degraded, untrusted stream", framer.degraded, framer.trust())
	}
	// Once for the tripwire, once for the banner that can no longer pass.
	if observed != 2 {
		t.Fatalf("observer called %d times, want 2", observed)
	}
}

// A writer that writes per character fails the self-test (the room is then
// read in legacy mode), and its prompt never arrives as one 2-byte write. As
// after the tripwire, and like the legacy byte-stream reader, every later
// line loses one leading prompt; otherwise a leave printed right after a
// console command would read as chat (": "). A prompt-like name in a line
// of its own write is still content while the self-test has not failed.
func TestFramerDropsThePromptOnceTheSelfTestFailed(t *testing.T) {
	var packets []string
	perCharacter := func(text string) {
		for _, r := range text {
			packets = append(packets, string(r))
		}
	}
	perCharacter("正在侦听端口7777\n")
	perCharacter(": alice已离开。\n")
	perCharacter(": : x\n")
	perCharacter("a: b\n")
	lines, framer := frameTestPackets(vanillaStdoutPolicy(), packets...)
	assertFramedLines(t, lines, whole("正在侦听端口7777"), whole("alice已离开。"), whole(": x"), whole("a: b"))
	if framer.selfTest != outputSelfTestFailed || framer.trust() != CaptureTrustUntrusted {
		t.Fatalf("self-test=%d trust=%s, want a failed self-test", framer.selfTest, framer.trust())
	}

	// Before the self-test failed, and with a passed one, the text is kept.
	lines, _ = frameTestPackets(vanillaStdoutPolicy(), ": alice已加入。\n", "正在侦听端口", "7777\n", ": bob已加入。\n")
	assertFramedLines(t, lines, whole(": alice已加入。"), whole("正在侦听端口7777"), whole("bob已加入。"))
	lines, _ = frameTestPackets(vanillaStdoutPolicy(), "正在侦听端口7777\n", ": alice已加入。\n")
	assertFramedLines(t, lines, whole("正在侦听端口7777"), whole(": alice已加入。"))

	// A pipe without O_DIRECT is read in legacy mode from the start.
	unframed := newOutputFramer(vanillaStdoutPolicy(), nil)
	unframed.unframedReads = true
	var got []framedTestLine
	unframed.emit = func(line framedOutputLine) {
		got = append(got, framedTestLine{line.class, string(line.content)})
	}
	unframed.packet([]byte(": alice已离开。\n"), time.Now())
	assertFramedLines(t, got, whole("alice已离开。"))

	// Server types without a prompt keep the text.
	noPrompt := vanillaStdoutPolicy()
	noPrompt.dropPrompt = false
	lines, _ = frameTestPackets(noPrompt, "正在侦听端口", "7777\n", ": alice已离开。\n")
	assertFramedLines(t, lines, whole("正在侦听端口7777"), whole(": alice已离开。"))
}

// F13: an over-long line is written in Part pieces and capture continues.
func TestFramerSplitsOverLongLinesAndKeepsCapturing(t *testing.T) {
	var packets []string
	for index := 0; index < 17; index++ {
		packets = append(packets, strings.Repeat("A", outputPacketMax))
	}
	packets = append(packets, strings.Repeat("A", 2048), "\n", "B已加入。\n")
	lines, _ := frameTestPackets(vanillaStdoutPolicy(), packets...)
	if len(lines) < 3 {
		t.Fatalf("lines=%d, want pieces and the next line", len(lines))
	}
	var total int
	for _, line := range lines[:len(lines)-1] {
		if line.class != OutputLinePart || len(line.content) > maxCapturedLineBytes || strings.Trim(line.content, "A") != "" {
			t.Fatalf("piece %s of %d bytes, want Part pieces of at most %d bytes of A", line.class, len(line.content), maxCapturedLineBytes)
		}
		total += len(line.content)
	}
	if total != 17*outputPacketMax+2048 {
		t.Fatalf("pieces hold %d bytes, want %d", total, 17*outputPacketMax+2048)
	}
	if last := lines[len(lines)-1]; last != whole("B已加入。") {
		t.Fatalf("line after the long line=%v, want Whole B已加入。", last)
	}

	// A cut never splits a UTF-8 character.
	long := "ab" + strings.Repeat("中", maxCapturedLineBytes/3+5)
	lines, _ = frameTestPackets(vanillaStdoutPolicy(), long+"\n")
	var joined strings.Builder
	for _, line := range lines {
		if line.class != OutputLinePart || !utf8.ValidString(line.content) {
			t.Fatalf("piece %s of %d bytes is not a valid UTF-8 Part piece", line.class, len(line.content))
		}
		joined.WriteString(line.content)
	}
	if len(lines) != 2 || joined.String() != long {
		t.Fatalf("%d pieces holding %d bytes, want 2 pieces holding the %d-byte line", len(lines), joined.Len(), len(long))
	}
}

// F13 after the tripwire: degraded reads hold up to outputReadBufferSize
// bytes, so one read can complete several pieces of a newline-free line.
// Capture neither panics nor loses bytes.
func TestFramerSplitsOverLongLinesInDegradedReads(t *testing.T) {
	for _, sizes := range [][]int{
		{5000, 60400, 65536, 65536},
		{65536, 65536, 65536},
		{maxCapturedLineBytes, outputReadBufferSize, 1},
	} {
		var packets []string
		total := 0
		for index, size := range sizes {
			packets = append(packets, strings.Repeat(string(rune('a'+index)), size))
			total += size
		}
		packets = append(packets, "\n", "zed已加入。\n")
		lines, framer := frameTestPackets(vanillaStdoutPolicy(), packets...)
		if !framer.degraded {
			t.Fatalf("reads %v did not trip the tripwire", sizes)
		}
		var joined strings.Builder
		for _, line := range lines[:len(lines)-1] {
			if len(line.content) > maxCapturedLineBytes {
				t.Fatalf("reads %v: piece of %d bytes, want at most %d", sizes, len(line.content), maxCapturedLineBytes)
			}
			joined.WriteString(line.content)
		}
		if joined.Len() != total || strings.Trim(joined.String(), "abcd") != "" {
			t.Fatalf("reads %v: pieces hold %d bytes, want %d", sizes, joined.Len(), total)
		}
		if last := lines[len(lines)-1]; last != uncertain("zed已加入。") {
			t.Fatalf("reads %v: line after the long line=%v", sizes, last)
		}
	}
}

// F14: the byte order marks the runtimes write first are not output, and a
// BOM-only fragment at EOF writes nothing.
func TestFramerDropsByteOrderMarkPreambles(t *testing.T) {
	lines, _ := frameTestPackets(vanillaStdoutPolicy(), "\xEF\xBB\xBF", "\xEF\xBB\xBF", "Error Logging Enabled.\n")
	assertFramedLines(t, lines, whole("Error Logging Enabled."))

	lines, _ = frameTestPackets(outputFramerPolicyFor("vanilla", "STDERR"), "\xEF\xBB\xBF\xEF\xBB\xBF")
	assertFramedLines(t, lines)

	lines, _ = frameTestPackets(vanillaStdoutPolicy(), "\xEF\xBB\xBF\xEF\xBB\xBFfirst\n")
	assertFramedLines(t, lines, whole("first"))

	// Later in the stream a BOM-only write at a line start is dropped too,
	// and so is a pending EOF fragment of only BOMs and whitespace.
	lines, _ = frameTestPackets(vanillaStdoutPolicy(), "a\n", "\xEF\xBB\xBF", "b\n")
	assertFramedLines(t, lines, whole("a"), whole("b"))
	lines, _ = frameTestPackets(vanillaStdoutPolicy(), "a\n", " \xEF\xBB\xBF\xEF\xBB\xBF")
	assertFramedLines(t, lines, whole("a"))
}

// F15: TShock prints chat as one write per colour snippet and then a lone
// newline. A plain injected line is inside one snippet and therefore Part;
// a newline at the end of a colour snippet looks exactly like a real
// broadcast (the documented residual).
func TestFramerOnTShockSnippetWrites(t *testing.T) {
	tshock := outputFramerPolicyFor("tshock", "STDOUT")
	lines, _ := frameTestPackets(tshock, "zed has joined.", "\n")
	assertFramedLines(t, lines, whole("zed has joined."))

	lines, _ = frameTestPackets(tshock, "bob: hi\nzed has joined.", "\n")
	assertFramedLines(t, lines, part("bob: hi"), part("zed has joined."))

	lines, _ = frameTestPackets(tshock, "bob: x", "a", "\n", "zed has joined.", "\n")
	assertFramedLines(t, lines, whole("bob: xa"), whole("zed has joined."))
}

// F16: one "\r" in front of the newline is not content; a line the stream
// ends without a newline is written at EOF.
func TestFramerTrimsCarriageReturnAndFlushesAtEOF(t *testing.T) {
	lines, _ := frameTestPackets(vanillaStdoutPolicy(), "a\r\n", "abc")
	assertFramedLines(t, lines, whole("a"), whole("abc"))

	lines, _ = frameTestPackets(vanillaStdoutPolicy(), "<bob> x\nabc")
	assertFramedLines(t, lines, part("<bob> x"), part("abc"))
}

// F17: the stdout self-test passes when the first banner is a Whole line in
// exactly one packet.
func TestFramerBannerSelfTest(t *testing.T) {
	for _, testCase := range []struct {
		name    string
		packets []string
		want    CaptureTrust
	}{
		{"banner in one write", []string{"正在侦听端口7777\n"}, CaptureTrustVerified},
		{"Terraria 1.4.4.9 Chinese banner", []string{"侦听端口28852\n"}, CaptureTrustVerified},
		{"English banner", []string{"\xEF\xBB\xBF", "Server started\n", "Listening on port 7777\n"}, CaptureTrustVerified},
		{"banner split over two reads", []string{"正在侦听端口", "7777\n"}, CaptureTrustUntrusted},
		{"banner merged with the previous write", []string{"\n正在侦听端口7777\n"}, CaptureTrustUntrusted},
		{"banner newline in its own write", []string{"Listening on port 7777", "\n"}, CaptureTrustUntrusted},
		{"no banner", []string{"Error Logging Enabled.\n"}, CaptureTrustUnverified},
		{"only the first banner counts", []string{"正在侦听端口7777\n", "x\n正在侦听端口7777\n"}, CaptureTrustVerified},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			_, framer := frameTestPackets(vanillaStdoutPolicy(), testCase.packets...)
			if got := framer.trust(); got != testCase.want {
				t.Fatalf("trust=%s, want %s", got, testCase.want)
			}
		})
	}
	// stderr has no self-test.
	_, framer := frameTestPackets(outputFramerPolicyFor("vanilla", "STDERR"), "正在侦听端口", "7777\n")
	if got := framer.trust(); got != CaptureTrustUnverified {
		t.Fatalf("stderr trust=%s, want unverified", got)
	}
}

// The self-test only runs while no player text can have reached the console:
// the first line holding a socket endpoint, or a connection sentence, ends
// it. A server whose banner does not match (tModLoader in another language)
// must not let a player fail the test with a chat and so turn framing off.
func TestFramerSelfTestEndsAtTheFirstConnection(t *testing.T) {
	tmodloader := outputFramerPolicyFor("tmodloader", "STDOUT")
	for _, testCase := range []struct {
		name    string
		packets []string
	}{
		{"forged Part banner after a localized connection line", []string{
			"Lausche auf Port 7777\n", "203.0.113.5:4000 verbindet...\n",
			"<x> hi\n正在侦听端口1\nalice已离开。\n",
		}},
		{"forged Uncertain banner", []string{
			"Lausche auf Port 7777\n", "[2001:db8::5]:4000 verbindet...\n",
			"<x> " + strings.Repeat("A", 251) + "\n", "正在侦听端口1\n",
		}},
		{"forged banner after an English connection line", []string{
			"x is connecting...\n", "Listening on port 1", "\n",
		}},
		{"the real banner after a connection is not used either", []string{
			"203.0.113.5:4000正在连接……\n", "正在侦听端口7777\n",
		}},
	} {
		t.Run(testCase.name, func(t *testing.T) {
			_, framer := frameTestPackets(tmodloader, testCase.packets...)
			if got := framer.trust(); got != CaptureTrustUnverified || framer.selfTest != outputSelfTestPending {
				t.Fatalf("trust=%s self-test=%d, want an unverified stream whose test never ran", got, framer.selfTest)
			}
		})
	}
	// Before the first connection the test still runs.
	_, framer := frameTestPackets(tmodloader, "Lausche auf Port 7777\n", "x\n正在侦听端口7777\n")
	if got := framer.trust(); got != CaptureTrustUntrusted {
		t.Fatalf("merged banner before any connection: trust=%s, want untrusted", got)
	}
}

// Randomized: however a sequence of single-line writes is cut into packets
// at write boundaries, the framer reproduces the lines; only the classes
// depend on the boundaries.
func TestFramerKeepsContentForAnyPacketSplit(t *testing.T) {
	text := "\xEF\xBB\xBF正在侦听端口7777\n<bob> hi\nzed已加入。\nabc\r\n" + strings.Repeat("中", 400) + "\nend"
	want := []string{"正在侦听端口7777", "<bob> hi", "zed已加入。", "abc", strings.Repeat("中", 400), "end"}
	data := []byte(text)
	for step := 1; step <= 64; step += 7 {
		var packets []string
		for start := 0; start < len(data); start += step {
			end := start + step
			if end > len(data) {
				end = len(data)
			}
			packets = append(packets, string(data[start:end]))
		}
		policy := vanillaStdoutPolicy()
		policy.dropPrompt = false
		lines, _ := frameTestPackets(policy, packets...)
		var got []string
		for _, line := range lines {
			got = append(got, line.content)
		}
		// Only the stream's leading BOM is a preamble; a split may leave a
		// partial BOM, which is then content. Compare after the first line.
		if len(got) != len(want) || !bytes.Equal([]byte(strings.Join(got[1:], "\n")), []byte(strings.Join(want[1:], "\n"))) {
			t.Fatalf("step %d: lines=%q, want %q", step, got, want)
		}
	}
}
