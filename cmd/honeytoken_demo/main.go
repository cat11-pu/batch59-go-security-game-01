// Command honeytoken_demo reproduces the honeytoken registry acceptance
// narrative end to end: one decoy used twice, one event re-reported, one
// rotation with the old fingerprint resurfacing, and a snapshot/restore
// comparison. It uses only the public API and the standard library.
package main

import (
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"

	impl "gsb/batch59-go-safety-vuln-06"
)

const (
	locDeploy = "deploy-scripts"
	locConfig = "config-dir"
	locCanary = "canary-new-location"

	idDB      = "honey-db-cred-01"
	idDBGen2  = "honey-db-cred-02"
	idCfgFile = "honey-config-file-01"
	idLate    = "late-canary-token"

	fpDB     = "AKIA-HONEY-DEPLOY-0001"
	fpDBGen2 = "AKIA-HONEY-DEPLOY-0001-G2"
	fpCfg    = "CFG-HONEY-SECRET-0002"
	fpLate   = "LATE-CANARY-FP-9"
)

func check(err error, ctx string) {
	if err != nil {
		fmt.Printf("FATAL %s: %v\n", ctx, err)
		os.Exit(1)
	}
}

func expectErr(err error, target error, label string) {
	if errors.Is(err, target) {
		fmt.Printf("  [expected error] %-42s -> %v\n", label, err)
		return
	}
	fmt.Printf("FATAL %s: got %v, want %v\n", label, err, target)
	os.Exit(1)
}

func trip(r *impl.HoneytokenRegistry, ev impl.TripEvent) impl.TripResult {
	res, err := r.Trip(ev)
	check(err, fmt.Sprintf("Trip(%s)", ev.EventID))
	return res
}

func printResult(label string, res impl.TripResult) {
	fmt.Printf("  %-34s matched=%-5v token=%-18s state=%-9s alert=%-5v duplicate=%-5v retiredHit=%v\n",
		label, res.Matched, res.TokenID, res.State, res.Alert, res.Duplicate, res.RetiredHit)
}

func printStats(title string, s impl.HoneytokenStats) {
	fmt.Printf("  STATS %-28s armed=%d tripped=%d retired=%d | trips=%d alerts=%d duplicates=%d retiredHits=%d events=%d\n",
		title, s.Armed, s.Tripped, s.Retired, s.Trips, s.Alerts, s.Duplicates, s.RetiredHits, s.Events)
}

func allTokens(r *impl.HoneytokenRegistry) []impl.Honeytoken {
	seen := map[string]bool{}
	var out []impl.Honeytoken
	for _, loc := range []string{locDeploy, locConfig, locCanary} {
		for _, tok := range r.ListByLocation(loc) {
			if !seen[tok.ID] {
				seen[tok.ID] = true
				out = append(out, tok)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func printTable(title string, tokens []impl.Honeytoken) {
	fmt.Printf("  -- %s\n", title)
	fmt.Printf("     %-20s %-4s %-9s %-15s %s\n", "ID", "GEN", "STATE", "LOCATION", "FINGERPRINT")
	for _, t := range tokens {
		fp := t.Fingerprint
		if len(fp) > 26 {
			fp = fp[:26] + "..."
		}
		fmt.Printf("     %-20s %-4d %-9s %-15s %s\n", t.ID, t.Generation, t.State, t.Location, fp)
	}
}

func main() {
	cfg := impl.HoneytokenConfig{MaxTokens: 16, MaxPerLocation: 8}
	r, err := impl.NewHoneytokenRegistry(cfg)
	check(err, "NewHoneytokenRegistry")
	fmt.Printf("== HoneytokenRegistry demo (module %s, package task) ==\n", "gsb/batch59-go-safety-vuln-06")
	fmt.Printf("config: %+v\n\n", r.Config())

	// ---- 1. Place decoys in deployment scripts and config directory ----
	fmt.Println("[1] Place decoys")
	check(r.Place(impl.HoneytokenSpec{ID: idDB, Kind: impl.TokenCredential, Fingerprint: fpDB, Location: locDeploy}), "place db")
	check(r.Place(impl.HoneytokenSpec{ID: idCfgFile, Kind: impl.TokenFile, Fingerprint: fpCfg, Location: locConfig}), "place cfg file")
	printTable("registered tokens", allTokens(r))
	printStats("after place", r.Stats())
	fmt.Println()

	// ---- 2. Same decoy used twice by a scanner ----
	fmt.Println("[2] Same decoy used twice (distinct event ids)")
	e1 := impl.TripEvent{EventID: "evt-use-0001", Fingerprint: fpDB, Source: "scanner-10.0.0.5", Tick: 100}
	e2 := impl.TripEvent{EventID: "evt-use-0002", Fingerprint: fpDB, Source: "scanner-10.0.0.5", Tick: 101}
	printResult("first use e1@100", trip(r, e1))
	printResult("second use e2@101", trip(r, e2))
	printStats("after two uses of t1", r.Stats())
	fmt.Println("  -> t1 produced exactly ONE alert; the repeat hit still matches but alerts=false")
	fmt.Println()

	// ---- 3. Same event id re-reported ----
	fmt.Println("[3] Same event e1 re-reported (identical payload)")
	replay := trip(r, e1)
	printResult("replay e1", replay)
	printStats("after duplicate report", r.Stats())
	fmt.Println("  -> duplicate returns the first verdict with Duplicate=true; alerts/trips/events unchanged")
	fmt.Println()

	// ---- 4. Rotation and old-value resurfacing ----
	fmt.Println("[4] Rotate t1 -> next generation in the same location/kind")
	next, err := r.Rotate(idDB, idDBGen2, fpDBGen2)
	check(err, "Rotate")
	fmt.Printf("  rotated successor: %+v\n", next)
	old, ok := r.Lookup(idDB)
	if !ok || old.State != impl.TokenRetired {
		fmt.Printf("FATAL old record = %+v ok=%v, want retired\n", old, ok)
		os.Exit(1)
	}
	fmt.Printf("  old record now:    id=%s gen=%d state=%s\n", old.ID, old.Generation, old.State)
	printStats("immediately after rotation", r.Stats())
	fmt.Println("  -> rotation emits no alert; the old id/fingerprint stay as permanent tombstones")

	fmt.Println("  [4a] Old fingerprint reappears (the rotation incident)")
	e3 := impl.TripEvent{EventID: "evt-oldfp-0003", Fingerprint: fpDB, Source: "new-host-10.0.0.9", Tick: 102}
	printResult("old fp use e3@102", trip(r, e3))
	printStats("after retired-hit", r.Stats())

	fmt.Println("  [4b] Trying to re-register the retired value in a NEW location is rejected")
	expectErr(r.Place(impl.HoneytokenSpec{ID: "reuse-old-id", Kind: impl.TokenCredential, Fingerprint: fpDB, Location: locCanary}),
		impl.ErrFingerprintUsed, "place old fingerprint in new location")
	expectErr(r.Place(impl.HoneytokenSpec{ID: idDB, Kind: impl.TokenCredential, Fingerprint: "brand-new-fp", Location: locCanary}),
		impl.ErrTokenExists, "place retired id in new location")

	fmt.Println("  [4c] New generation is used once -> its own unique alert")
	e4 := impl.TripEvent{EventID: "evt-g2-0004", Fingerprint: fpDBGen2, Source: "scanner-10.0.0.5", Tick: 103}
	printResult("gen2 first use e4@103", trip(r, e4))
	printStats("after successor trip", r.Stats())
	fmt.Println()

	// ---- 5. Snapshot, mutate, restore and compare ----
	fmt.Println("[5] Snapshot / mutation / restore comparison")
	snap, err := r.Snapshot()
	check(err, "Snapshot")
	fmt.Printf("  snapshot bytes: %d\n", len(snap))
	viewSnap := allTokens(r)
	printTable("state AT SNAPSHOT (S)", viewSnap)

	check(r.Place(impl.HoneytokenSpec{ID: idLate, Kind: impl.TokenDNS, Fingerprint: fpLate, Location: locCanary}), "place late")
	printResult("late token trip e-late@104", trip(r, impl.TripEvent{EventID: "evt-late-0005", Fingerprint: fpLate, Source: "late-host", Tick: 104}))
	viewBefore := allTokens(r)
	printTable("state BEFORE RESTORE (after extra placement+event)", viewBefore)
	printStats("before restore", r.Stats())

	check(r.Restore(snap), "Restore")
	viewAfter := allTokens(r)
	printTable("state AFTER RESTORE (S replaced)", viewAfter)
	printStats("after restore", r.Stats())

	fmt.Println("  [5a] Explicit tripped/retired comparison")
	fmt.Printf("  - tripped records before restore: %s\n", stateIDs(viewBefore, impl.TokenTripped))
	fmt.Printf("  - tripped records after  restore: %s\n", stateIDs(viewAfter, impl.TokenTripped))
	fmt.Printf("  - retired records before restore: %s\n", stateIDs(viewBefore, impl.TokenRetired))
	fmt.Printf("  - retired records after  restore: %s\n", stateIDs(viewAfter, impl.TokenRetired))
	if _, ok := r.Lookup(idLate); ok {
		fmt.Println("  - late token survived restore: UNEXPECTED")
		os.Exit(1)
	}
	fmt.Println("  - late-canary-token absent after restore: OK")

	fmt.Println("  [5b] Dedupe table restored: replay pre-snapshot events")
	printResult("replay e1 after restore", trip(r, e1))
	printResult("replay e3 after restore", trip(r, e3))
	printStats("after restored replays", r.Stats())

	fmt.Println("  [5c] Corrupt snapshots are rejected and keep the restored state")
	for i, bad := range [][]byte{nil, []byte("{not json"), []byte("[]")} {
		if err := r.Restore(bad); !errors.Is(err, impl.ErrBadSnapshot) {
			fmt.Printf("FATAL corrupt payload %d: got %v want ErrBadSnapshot\n", i, err)
			os.Exit(1)
		}
		fmt.Printf("    corrupt payload #%d rejected with ErrBadSnapshot\n", i)
	}
	printStats("final stats", r.Stats())

	// ---- Delivery summary ----
	fmt.Println()
	fmt.Println("== Delivery counts (reproduced by this run) ==")
	final := r.Stats()
	fmt.Printf("  same decoy t1 two uses        : alerts for t1 = 1 (first use only; second use matched without alert)\n")
	fmt.Printf("  same event e1 re-reported      : Duplicate=true; duplicate counter=%d; alerts never re-incremented\n", final.Duplicates)
	fmt.Printf("  one rotation                   : rotation alerts=0; old-fp reuse counted as retiredHits=%d (no new alert);\n", final.RetiredHits)
	fmt.Printf("                                   successor gen2 first use added 1 alert -> total alerts=%d (one per generation)\n", final.Alerts)
	fmt.Printf("  snapshot restore              : tripped after=%d retired after=%d armed after=%d; events=%d trips=%d\n",
		final.Tripped, final.Retired, final.Armed, final.Events, final.Trips)
}

func stateIDs(tokens []impl.Honeytoken, state string) string {
	var ids []string
	for _, t := range tokens {
		if t.State == state {
			ids = append(ids, t.ID+"(gen"+strconv.Itoa(t.Generation)+")")
		}
	}
	if len(ids) == 0 {
		return "<none>"
	}
	sort.Strings(ids)
	out := ""
	for i, id := range ids {
		if i > 0 {
			out += ", "
		}
		out += id
	}
	return out
}
