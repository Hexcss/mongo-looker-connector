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
		for i := range maxKeys {
			b.Begin(strconv.Itoa(i), time.Second, 1, 1)(true)
		}
		if b.Begin("new", time.Second, 1, 1) != nil {
			t.Fatal("exceeded active identity bound")
		}
		time.Sleep(2 * time.Second)
		if after := b.Begin("new", time.Second, 1, 1); after == nil {
			t.Fatal("expired identities retained")
		} else {
			after(false)
		}
	})
}
