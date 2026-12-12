package admission

import (
	"strconv"
	"testing"
	"testing/synctest"
	"time"
)

func TestBudgetIsolatesAndExpiresReservations(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var b Budget
		begin := func(key string) func(bool) { return b.Begin(key, time.Second, 2, 1) }
		first := begin("one")
		if first == nil || begin("one") != nil {
			t.Fatal("pending attempt must reserve capacity")
		}
		first(false)
		for range 2 {
			finish := begin("one")
			if finish == nil {
				t.Fatal("successful check consumed the failure allowance")
			}
			finish(true)
		}
		if begin("one") != nil {
			t.Fatal("two failures must exhaust the burst")
		}
		if other := begin("two"); other == nil {
			t.Fatal("another client lost its allowance")
		} else {
			other(false)
		}
		time.Sleep(time.Second)
		if retry := begin("one"); retry == nil {
			t.Fatal("first retry did not refill")
		} else {
			retry(true)
		}
	})
}

func TestBudgetBoundsActiveIdentities(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var b Budget
		begin := func(key string) func(bool) { return b.Begin(key, time.Second, 1, 1) }
		reserved := begin("reserved")
		for i := range maxKeys - 1 {
			begin(strconv.Itoa(i))(true)
		}
		pending := begin("first overflow")
		if pending == nil {
			t.Fatal("all new identities lost admission at the table limit")
		}
		if begin("first overflow") != nil || begin("0") != nil {
			t.Fatal("ignored concurrent or existing failed check")
		}
		// Hold a single overflow reservation. At least one independent lane should
		// still allow a new connection, while the dedicated table stays bounded.
		granted := false
		for i := range 256 {
			if finish := begin("another" + strconv.Itoa(i)); finish != nil {
				finish(false)
				granted = true
				break
			}
		}
		if !granted || len(b.keys) != maxKeys {
			t.Fatal("overflow denied independent work or expanded the active table")
		}
		reserved(false)
		if begin("first overflow") != nil {
			t.Fatal("a free dedicated slot bypassed an in-flight overflow reservation")
		}
		pending(true)
		if begin("first overflow") != nil {
			t.Fatal("a free dedicated slot bypassed charged overflow debt")
		}
		time.Sleep(2 * time.Second)
		if after := begin("first overflow"); after == nil {
			t.Fatal("overflow debt did not refill")
		} else {
			after(false)
		}
		if len(b.keys) != 0 {
			t.Fatal("drained identities were retained")
		}
	})
}
