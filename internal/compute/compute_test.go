package compute_test

import (
	"slices"
	"testing"

	"code.kilantis.com/ordos/internal/compute"
)

func TestInherit_KeepsDeclaredAmountsAndFillsTheOthers(t *testing.T) {
	base := compute.Resources{
		Requests: compute.Amounts{CPU: "500m", Memory: "1Gi"},
		Limits:   compute.Amounts{CPU: "2", Memory: "4Gi", Disk: "20Gi"},
	}
	child := compute.Resources{Limits: compute.Amounts{Memory: "8Gi"}}
	got := compute.Inherit(base, child)
	want := compute.Resources{
		Requests: compute.Amounts{CPU: "500m", Memory: "1Gi"},
		Limits:   compute.Amounts{CPU: "2", Memory: "8Gi", Disk: "20Gi"},
	}
	if got != want {
		t.Errorf("Inherit = %+v, want %+v", got, want)
	}
}

func TestParse_UnitsAndInvalidAmounts(t *testing.T) {
	parsed, problems := compute.Parse(compute.Resources{
		Requests: compute.Amounts{CPU: "250m", Memory: "512Mi", Disk: "1G"},
		Limits:   compute.Amounts{CPU: "1.5", Memory: "2Gi"},
	})
	if len(problems) != 0 {
		t.Fatalf("problems = %+v", problems)
	}
	want := compute.Parsed{
		Requests: compute.Values{CPU: 250, Memory: 512 << 20, Disk: 1_000_000_000},
		Limits:   compute.Values{CPU: 1500, Memory: 2 << 30},
	}
	if parsed != want {
		t.Errorf("Parse = %+v, want %+v", parsed, want)
	}

	_, problems = compute.Parse(compute.Resources{
		Requests: compute.Amounts{CPU: "two", Memory: "0"},
		Limits:   compute.Amounts{Memory: "-1Gi", Disk: "9Ei"},
	})
	fields := make([]string, 0, len(problems))
	for _, problem := range problems {
		fields = append(fields, problem.Field)
	}
	if want := []string{"requests.cpu", "requests.memory", "limits.memory", "limits.disk"}; !slices.Equal(fields, want) {
		t.Errorf("problem fields = %v, want %v (%+v)", fields, want, problems)
	}
}

func TestCheck_RequestsFitLimitsAndTheMaximum(t *testing.T) {
	maximum := compute.Values{CPU: 4000, Memory: 8 << 30}
	resources := compute.Resources{
		Requests: compute.Amounts{CPU: "3", Memory: "16Gi"},
		Limits:   compute.Amounts{CPU: "2", Memory: "16Gi", Disk: "100Gi"},
	}
	_, problems := compute.Check(resources, maximum)
	want := []compute.Problem{
		{Field: "requests.cpu", Want: "at most the limit of 2", Got: "3"},
		{Field: "requests.memory", Want: "at most the project maximum of 8Gi", Got: "16Gi"},
		{Field: "limits.memory", Want: "at most the project maximum of 8Gi", Got: "16Gi"},
	}
	if !slices.Equal(problems, want) {
		t.Errorf("Check problems = %+v, want %+v", problems, want)
	}
}

func TestPolicyCheck_DefaultsMustFitTheMaximum(t *testing.T) {
	policy := compute.Policy{
		Defaults: compute.Resources{Limits: compute.Amounts{Memory: "8Gi"}},
		Maximum:  compute.Amounts{Memory: "4Gi"},
	}
	problems := policy.Check()
	if len(problems) != 1 || problems[0].Field != "defaults.limits.memory" {
		t.Errorf("Check = %+v, want one defaults.limits.memory problem", problems)
	}
	if problems := (compute.Policy{Maximum: compute.Amounts{CPU: "lots"}}).Check(); len(problems) != 1 || problems[0].Field != "maximum.cpu" {
		t.Errorf("Check = %+v, want one maximum.cpu problem", problems)
	}
}

func TestResolve_AppliesDefaultsAndLowersAmountsAboveTheirBound(t *testing.T) {
	policy := compute.Policy{
		Defaults: compute.Resources{
			Requests: compute.Amounts{CPU: "100m", Memory: "256Mi"},
			Limits:   compute.Amounts{Memory: "1Gi"},
		},
		Maximum: compute.Amounts{Memory: "2Gi"},
	}
	parsed, adjusted, err := policy.Resolve(compute.Resources{
		Requests: compute.Amounts{Memory: "3Gi"},
		Limits:   compute.Amounts{Memory: "4Gi", CPU: "1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := compute.Parsed{
		Requests: compute.Values{CPU: 100, Memory: 2 << 30},
		Limits:   compute.Values{CPU: 1000, Memory: 2 << 30},
	}
	if parsed != want {
		t.Errorf("Resolve = %+v, want %+v", parsed, want)
	}
	if len(adjusted) != 2 {
		t.Errorf("adjustments = %q, want the memory limit and request lowered", adjusted)
	}
}

func TestResolve_LowersARequestAboveItsLimit(t *testing.T) {
	parsed, adjusted, err := compute.Policy{}.Resolve(compute.Resources{
		Requests: compute.Amounts{CPU: "2"},
		Limits:   compute.Amounts{CPU: "500m"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if parsed.Requests.CPU != 500 || len(adjusted) != 1 {
		t.Errorf("Resolve = %+v %q, want the CPU request lowered to 500m", parsed, adjusted)
	}
}

func TestResolve_RefusesInvalidDeclarations(t *testing.T) {
	if _, _, err := (compute.Policy{}).Resolve(compute.Resources{Limits: compute.Amounts{CPU: "fast"}}); err == nil {
		t.Error("Resolve accepted an invalid CPU limit")
	}
}
