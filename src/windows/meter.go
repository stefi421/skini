package main

import (
	"math"
	"time"
)

// meter računa brzinu i preostalo vreme za ceo posao (slika + zvuk zajedno).
// YouTube šalje podatke na mahove, pa se trenutna brzina ublažava, a vreme odbrojava.
type meter struct {
	total   float64 // procena svega što treba skinuti
	last    time.Time
	begun   time.Time
	lastAt  float64
	rate    float64
	eta     float64
	samples int
}

func (m *meter) add(now time.Time, done float64) (changed bool) {
	if m.last.IsZero() {
		m.last, m.begun, m.lastAt = now, now, done
		return false
	}
	dt := now.Sub(m.last).Seconds()
	if dt < 1 {
		return false
	}
	raw := math.Max(0, done-m.lastAt) / dt
	m.last, m.lastAt = now, done
	m.samples++
	if m.samples == 1 {
		m.rate = raw
	} else {
		m.rate += (raw - m.rate) * (1 - math.Exp(-dt/4))
	}
	if m.rate <= 0 || m.total <= 0 {
		return true
	}
	left := math.Max(0, m.total-done) / m.rate
	if m.eta == 0 {
		m.eta = left
	} else {
		want := math.Max(0, m.eta-dt) // sat koji otkucava, pa blago ka novoj proceni
		m.eta = want + (left-want)*(1-math.Exp(-dt/5))
	}
	return true
}

// ready: prva sekunda-dve još ništa ne govore.
func (m *meter) ready() bool { return m.samples >= 2 }
