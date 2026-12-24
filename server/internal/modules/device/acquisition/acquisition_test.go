package acquisition

import (
	"slices"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"
	pb "stone-links/server/gen/device/v1"
	pg "stone-links/server/internal/modules/device/adapter/postgres"
)

func TestNumericDomain(t *testing.T) {
	for _, in := range []string{"-0", "0.000001", "999999999999999", "-123456789.123456"} {
		if number(in, false) == nil {
			t.Errorf("rejected %q", in)
		}
	}
	for _, in := range []string{"", "NaN", "Inf", "-.2", "2e-5", "0.0000001", "1234567890123456", " 1", "1."} {
		if number(in, false) != nil {
			t.Errorf("accepted %q", in)
		}
	}
	if !bounds(ptr("-20"), ptr("0"), ptr("-0"), false) || bounds(ptr("-19"), ptr("-20"), nil, false) || bounds(nil, nil, ptr("2.0"), true) {
		t.Fatal("bounds or integer precision")
	}
}

func TestMaskAndParameterPresence(t *testing.T) {
	if mask([]int32{0}, true) || mask([]int32{1, 1}, true) || mask([]int32{1}, true, true) || !mask([]int32{2}, false, true) {
		t.Fatal("patch presence")
	}
	p := &pb.ParameterDefinition{Key: "offset", Name: "偏移", Kind: "NUMBER", Lower: ptr("-5"), Upper: ptr("0"), Required: ptr(true), DefaultValue: ptr("0")}
	m := &pb.AcquisitionMode{Parameters: []*pb.ParameterDefinition{p}}
	if parameters(m.Parameters) != nil || actual(m, nil) == nil || actual(m, []*pb.ParameterSetting{{Key: "offset", Value: "0"}}) != nil {
		t.Fatal("missing is different from zero")
	}
	if actual(m, []*pb.ParameterSetting{{Key: "offset", Value: ""}}) == nil {
		t.Fatal("empty numeric parameter")
	}
	p.Kind = "BOOLEAN"
	if parameters(m.Parameters) == nil {
		t.Fatal("boolean with a range")
	}
	if channelPatch(new(pb.ChannelDraft), &pb.PreviewChannelChangeRequest{
		Draft: &pb.ChannelDraft{Code: ptr("CH02"), Name: ptr("label")}, ChangedFields: []pb.ChannelField{pb.ChannelField_CHANNEL_FIELD_NAME},
	}) == nil {
		t.Fatal("code changes must be rejected")
	}
}

func TestFieldIntervals(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	t1, t2 := t0.Add(time.Hour), t0.Add(2*time.Hour)
	m := func(id string, at time.Time) *pb.DeviceMetric {
		return &pb.DeviceMetric{MetricId: id, ChannelId: ptr("c"), Definition: &pb.MetricDraft{MetricKey: ptr("signal")}, ValidFrom: stamp(at)}
	}
	first, next := m("voltage", t0), m("current", t2)
	first.ValidTo = stamp(t1)
	data := timeline{positions: []*pb.AcquisitionChannel{{ChannelId: "c", Configuration: &pb.ChannelDraft{Name: ptr("CH01")}, ValidFrom: stamp(t0)}}, outputs: []*pb.DeviceMetric{first, next}}
	for ts, want := range map[time.Time]string{t0: "voltage", t1.Add(-time.Microsecond): "voltage", t1: "", t2: "current"} {
		got, err := data.selected("c", "signal", ts)
		if err != nil || got.GetMetricId() != want {
			t.Fatalf("%v: %v %v", ts, got, err)
		}
	}
	link := &pb.DeviceConnection{ChannelId: "c", ValidFrom: stamp(t0)}
	segs := data.segments(link, nil, nil, t2, true)
	if len(segs) != 3 || len(segs[1].Metrics) != 0 || segs[2].Metrics[0].MetricId != "current" {
		t.Fatal("historical gap lost")
	}
	if len(data.segments(link, stamp(t1), stamp(t2), t2, true)) != 1 {
		t.Fatal("wrong clipped interval")
	}
	data.outputs = append(data.outputs, m("overlap", t2))
	if _, err := data.selected("c", "signal", t2); err == nil {
		t.Fatal("ambiguous measurement")
	}
}

func TestDisabledReferenceCannotMove(t *testing.T) {
	old := &pb.CapabilityDraft{LocalMetrics: []*pb.CapabilityMetric{{StandardId: "std", Nature: "RAW", MetricKey: ptr("v")}}}
	lib := map[string]*pb.MetricStandard{"std": {Enabled: false}}
	next := proto.CloneOf(old)
	if retainedReferences(old, next, lib) != nil {
		t.Fatal("retained reference")
	}
	next.LocalMetrics[0].MetricKey = ptr("other")
	if retainedReferences(old, next, lib) == nil {
		t.Fatal("disabled reference moved")
	}
	lib["std"].Enabled = true
	if retainedReferences(old, next, lib) != nil {
		t.Fatal("new active reference")
	}
}

func TestPreviewLocksAndOperationKinds(t *testing.T) {
	r := new(request)
	if _, e := r.build(&pb.PreviewStandardChangeRequest{Action: "DELETE"}, pg.Operation{}); e == nil {
		t.Fatal("deletion cannot use maintenance action")
	}
	c := change{request: r, view: &pb.AcquisitionPreview{Rows: []*pb.AcquisitionRow{{ChannelDraft: &pb.ChannelDraft{Modes: []*pb.AcquisitionMode{
		{Metrics: []*pb.CapabilityMetric{{StandardId: "c"}, {StandardId: "b"}}},
	}}}}}}
	s, m := c.lockSet(&pb.PreviewChannelGenerationRequest{Model: &pb.ModelTarget{ModelId: "model"}, LocalMetrics: []*pb.MetricDraft{{StandardId: ptr("a")}, {StandardId: ptr("c")}}})
	if !slices.Equal(s, []string{"a", "b", "c"}) || !slices.Equal(m, []string{"model"}) {
		t.Fatalf("lock order %v %v", s, m)
	}
}

func TestSharedBusBoundaries(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	child := &pb.AcquisitionChannel{ChannelId: "c", ValidFrom: stamp(t0), Configuration: &pb.ChannelDraft{Enabled: ptr(true), ParentId: ptr("bus")}}
	parent := &pb.AcquisitionChannel{ChannelId: "bus", ValidFrom: stamp(t0), ValidTo: stamp(t1), Configuration: &pb.ChannelDraft{Enabled: ptr(true)}}
	paused := &pb.AcquisitionChannel{ChannelId: "bus", ValidFrom: stamp(t1), Configuration: &pb.ChannelDraft{Enabled: ptr(false)}}
	data := timeline{positions: []*pb.AcquisitionChannel{parent, paused, child}}
	link := &pb.DeviceConnection{ChannelId: "c", ValidFrom: stamp(t0)}
	segments := data.segments(link, nil, nil, t1, true)
	if len(segments) != 2 || !segments[0].Enabled || segments[1].Enabled || !segments[1].ValidFrom.AsTime().Equal(t1) {
		t.Fatal("logical connection lost bus pause boundary")
	}
	paused.Configuration.Purpose = ptr("SHARED")
	f := facts{channels: map[string]*pb.AcquisitionChannel{"bus": paused, "c": child}, list: []*pb.AcquisitionChannel{paused, child}}
	if f.afterWiring("c", t0) || !f.afterWiring("c", t1) {
		t.Fatal("metric change crossed a parent boundary")
	}
	t2 := t1.Add(time.Hour)
	link.ValidTo = stamp(t2)
	f.links = []*pb.DeviceConnection{link}
	if f.afterDependencies(paused, t2.Add(-time.Microsecond)) || !f.afterDependencies(paused, t2) {
		t.Fatal("bus change crossed a child disconnection")
	}
}

func TestMetricPurposeByPositionAndInterval(t *testing.T) {
	t0 := time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	t1 := t0.Add(time.Hour)
	s := &pb.MetricStandard{StandardId: "temperature", Code: "temperature", Name: "温度", Natures: []string{"RAW"}, Enabled: true}
	c := change{request: &request{standards: map[string]*pb.MetricStandard{s.StandardId: s}}, view: new(pb.AcquisitionPreview)}
	draft := func(key, purpose string) *pb.MetricDraft {
		return &pb.MetricDraft{StandardId: &s.StandardId, MetricKey: ptr(key), Nature: ptr("RAW"), Purpose: ptr(purpose)}
	}
	previous := &pb.DeviceMetric{MetricId: "old", Standard: s, Definition: draft("air", "室温"), ValidFrom: stamp(t0), ValidTo: stamp(t1)}
	f := &facts{timeline: timeline{outputs: []*pb.DeviceMetric{previous}}}
	ch := &pb.AcquisitionChannel{ChannelId: "other", Configuration: new(pb.ChannelDraft), ValidFrom: stamp(t0)}
	for _, test := range []struct {
		position *pb.AcquisitionChannel
		purpose  string
		at       time.Time
		ok       bool
	}{
		{nil, " 室温 ", t1.Add(-time.Microsecond), false},
		{nil, "室温", t1, true},
		{nil, "柜温", t0, true},
		{ch, "室温", t0, true},
	} {
		m, err := c.createMetric(f, test.position, draft("another", test.purpose), stamp(test.at), nil, true, nil, new(pb.AcquisitionRow))
		if (err == nil && m != nil) != test.ok {
			t.Fatalf("position %q, purpose %q at %v: %v", test.position.GetChannelId(), test.purpose, test.at, err)
		}
	}
}
