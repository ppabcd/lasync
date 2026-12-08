package core

import (
	"testing"
	"time"
)

func TestBusyCableIsNotLeftForWifi(t *testing.T) {
	// the cable ping grew while our own upload filled it; WiFi pings faster but is far slower
	res := []pathRTT{{"192.168.0.8", 11 * time.Millisecond}, {"169.254.8.89", 36 * time.Millisecond}}
	next, why := nextPath("169.254.8.89", res)
	if why != pathKept || next.IP != "169.254.8.89" {
		t.Fatalf("got %s (%d), want to stay on the cable", next.IP, why)
	}
}

func TestCableReplacesWifiWhenItAppears(t *testing.T) {
	res := []pathRTT{{"169.254.8.89", time.Millisecond}, {"192.168.0.8", 9 * time.Millisecond}}
	if next, why := nextPath("192.168.0.8", res); why != pathUpgrade || next.IP != "169.254.8.89" {
		t.Fatalf("got %s (%d), want the cable", next.IP, why)
	}
}

func TestLostPathFallsBackToWhatAnswers(t *testing.T) {
	res := []pathRTT{{"192.168.0.8", 9 * time.Millisecond}}
	if next, why := nextPath("169.254.8.89", res); why != pathLost || next.IP != "192.168.0.8" {
		t.Fatalf("got %s (%d), want WiFi after the cable is gone", next.IP, why)
	}
}

func TestWifiPathsDoNotFlap(t *testing.T) {
	res := []pathRTT{{"10.0.0.2", 2 * time.Millisecond}, {"192.168.0.8", 30 * time.Millisecond}}
	if next, why := nextPath("192.168.0.8", res); why != pathKept || next.IP != "192.168.0.8" {
		t.Fatalf("got %s (%d), want to keep the working path", next.IP, why)
	}
}
