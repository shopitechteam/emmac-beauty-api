package service

import "testing"

func TestDeliveryZones(t *testing.T) {
	zone := func(id string) DeliveryOption {
		option, ok := FindDeliveryOption(id)
		if !ok {
			t.Fatalf("missing delivery option %q", id)
		}
		return option
	}
	nyahururu, nearby, rest, pickup := zone("nyahururu"), zone("nearby-towns"), zone("rest-of-kenya"), zone("pickup")

	fees := []struct {
		option   DeliveryOption
		subtotal int
		want     int
	}{
		{nyahururu, 100, 0},
		{nearby, 1499, 200},
		{nearby, 1500, 0},
		{rest, 5000, 350},
		{rest, 20000, 350},
		{pickup, 100, 0},
	}
	for _, c := range fees {
		if got := DeliveryFee(c.subtotal, c.option); got != c.want {
			t.Errorf("%s fee at %d = %d, want %d", c.option.ID, c.subtotal, got, c.want)
		}
	}

	if MeetsDeliveryMinimum(4999, rest) || !MeetsDeliveryMinimum(5000, rest) {
		t.Error("rest of Kenya needs a KSh 5,000 minimum")
	}
	if !MeetsDeliveryMinimum(1, nyahururu) || !MeetsDeliveryMinimum(1, pickup) {
		t.Error("local delivery and pickup have no minimum")
	}

	areas := []struct {
		option DeliveryOption
		county string
		want   bool
	}{
		{nyahururu, "Laikipia County", true},
		{nyahururu, " nyandarua ", true},
		{nyahururu, "Mombasa", false},
		{nearby, "Nakuru", true},
		{nearby, "Nyeri", true},
		{nearby, "Kisumu", false},
		{rest, "Kisumu", true},
		{pickup, "anything", true},
	}
	for _, c := range areas {
		if got := DeliveryAvailable(c.option, c.county); got != c.want {
			t.Errorf("%s serves %q = %v, want %v", c.option.ID, c.county, got, c.want)
		}
	}
}
