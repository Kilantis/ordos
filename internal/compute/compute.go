// Package compute defines job CPU, memory and disk requests and limits,
// with project defaults and maximum allowed amounts.
package compute

import (
	"fmt"
	"strconv"

	"k8s.io/apimachinery/pkg/api/resource"
)

// Amounts are Kubernetes quantities: CPU in cores, such as 500m or 2, memory
// and disk in bytes, such as 512Mi or 4Gi. An empty amount is unset.
type Amounts struct {
	CPU    string `json:"cpu,omitempty" doc:"CPU in cores, such as 500m or 2."`
	Memory string `json:"memory,omitempty" doc:"Memory in bytes, such as 512Mi or 4Gi."`
	Disk   string `json:"disk,omitempty" doc:"Container filesystem in bytes, such as 10Gi."`
}

// Resources are what a job container requests when it is scheduled and the
// amounts it may not exceed.
type Resources struct {
	Requests Amounts `json:"requests,omitzero" doc:"Amounts reserved for the container when it is scheduled."`
	Limits   Amounts `json:"limits,omitzero" doc:"Amounts the container may not exceed."`
}

// Inherit keeps each amount the child declares and takes the others from base.
func Inherit(base, child Resources) Resources {
	return Resources{Requests: inherit(base.Requests, child.Requests), Limits: inherit(base.Limits, child.Limits)}
}

func inherit(base, child Amounts) Amounts {
	if child.CPU == "" {
		child.CPU = base.CPU
	}
	if child.Memory == "" {
		child.Memory = base.Memory
	}
	if child.Disk == "" {
		child.Disk = base.Disk
	}
	return child
}

// Values are parsed amounts: CPU in thousandths of a core, memory and disk in
// bytes. Zero is unset.
type Values struct {
	CPU    int64
	Memory int64
	Disk   int64
}

// Parsed holds parsed requests and limits.
type Parsed struct {
	Requests Values
	Limits   Values
}

// Problem describes an invalid amount. Field is relative, such as requests.cpu.
type Problem struct {
	Field string
	Want  string
	Got   string
}

// Bounds keep parsed amounts, and Docker's nanocore conversion, within int64.
var (
	maxCPU   = resource.MustParse("1M")
	maxBytes = resource.MustParse("4Ei")
)

// Parse converts declared resources, reporting every invalid amount.
func Parse(r Resources) (Parsed, []Problem) {
	requests, problems := parseAmounts("requests", r.Requests)
	limits, more := parseAmounts("limits", r.Limits)
	return Parsed{Requests: requests, Limits: limits}, append(problems, more...)
}

func parseAmounts(field string, a Amounts) (Values, []Problem) {
	var values Values
	var problems []Problem
	for _, amount := range []struct {
		name, text, want string
		bound            resource.Quantity
		value            *int64
		milli            bool
	}{
		{"cpu", a.CPU, "a CPU quantity such as 500m or 2", maxCPU, &values.CPU, true},
		{"memory", a.Memory, "a memory quantity such as 512Mi or 4Gi", maxBytes, &values.Memory, false},
		{"disk", a.Disk, "a disk quantity such as 10Gi", maxBytes, &values.Disk, false},
	} {
		if amount.text == "" {
			continue
		}
		where := field + "." + amount.name
		quantity, err := resource.ParseQuantity(amount.text)
		switch {
		case err != nil:
			problems = append(problems, Problem{where, amount.want, strconv.Quote(amount.text)})
		case quantity.Sign() <= 0:
			problems = append(problems, Problem{where, "a positive amount", amount.text})
		case quantity.Cmp(amount.bound) > 0:
			problems = append(problems, Problem{where, "at most " + amount.bound.String(), amount.text})
		case amount.milli:
			*amount.value = quantity.MilliValue()
		default:
			*amount.value = quantity.Value()
		}
	}
	return values, problems
}

// Check parses r, then requires each request to fit its limit and every amount
// to fit maximum. A zero maximum leaves that amount unbounded.
func Check(r Resources, maximum Values) (Parsed, []Problem) {
	parsed, problems := Parse(r)
	if len(problems) > 0 {
		return parsed, problems
	}
	for _, amount := range pairs(r, parsed, maximum) {
		if amount.request > 0 && amount.limit > 0 && amount.request > amount.limit {
			problems = append(problems, Problem{"requests." + amount.name,
				"at most the limit of " + amount.limitText, amount.requestText})
		}
		if amount.maximum <= 0 {
			continue
		}
		if amount.request > amount.maximum {
			problems = append(problems, Problem{"requests." + amount.name,
				"at most the project maximum of " + amount.maximumText, amount.requestText})
		}
		if amount.limit > amount.maximum {
			problems = append(problems, Problem{"limits." + amount.name,
				"at most the project maximum of " + amount.maximumText, amount.limitText})
		}
	}
	return parsed, problems
}

type pair struct {
	name                                string
	request, limit, maximum             int64
	requestText, limitText, maximumText string
}

func pairs(r Resources, parsed Parsed, maximum Values) []pair {
	return []pair{
		{"cpu", parsed.Requests.CPU, parsed.Limits.CPU, maximum.CPU, r.Requests.CPU, r.Limits.CPU, formatCPU(maximum.CPU)},
		{"memory", parsed.Requests.Memory, parsed.Limits.Memory, maximum.Memory, r.Requests.Memory, r.Limits.Memory, formatBytes(maximum.Memory)},
		{"disk", parsed.Requests.Disk, parsed.Limits.Disk, maximum.Disk, r.Requests.Disk, r.Limits.Disk, formatBytes(maximum.Disk)},
	}
}

func formatCPU(millicores int64) string {
	return resource.NewMilliQuantity(millicores, resource.DecimalSI).String()
}

func formatBytes(bytes int64) string {
	return resource.NewQuantity(bytes, resource.BinarySI).String()
}

// Policy is the project's default resources and the largest amount a job may
// request or be limited to.
type Policy struct {
	Defaults Resources `json:"defaults" doc:"Amounts for jobs whose workflow, step and job leave them unset."`
	Maximum  Amounts   `json:"maximum" doc:"Largest request or limit a job may declare. An empty amount is unbounded."`
}

// Check validates the maximum, then the defaults against it.
func (p Policy) Check() []Problem {
	maximum, problems := parseAmounts("maximum", p.Maximum)
	if len(problems) > 0 {
		return problems
	}
	_, problems = Check(p.Defaults, maximum)
	for i := range problems {
		problems[i].Field = "defaults." + problems[i].Field
	}
	return problems
}

// MaximumValues parses the maximum amounts. Call Check first to validate them.
func (p Policy) MaximumValues() Values {
	maximum, _ := parseAmounts("maximum", p.Maximum)
	return maximum
}

// Resolve applies the project defaults to declared resources for a launch.
// Settings may have changed since the workflow was published, so amounts above
// the maximum are lowered to it and a request above its limit is lowered to the
// limit. Each adjustment is described for ordos log.
func (p Policy) Resolve(declared Resources) (Parsed, []string, error) {
	resources := Inherit(p.Defaults, declared)
	parsed, problems := Parse(resources)
	if len(problems) > 0 {
		problem := problems[0]
		return Parsed{}, nil, fmt.Errorf("compute.%s: want %s, got %s", problem.Field, problem.Want, problem.Got)
	}
	maximum := p.MaximumValues()
	var adjusted []string
	lower := func(field string, value *int64, bound int64, reason string, format func(int64) string) {
		if bound > 0 && *value > bound {
			adjusted = append(adjusted, fmt.Sprintf("%s lowered from %s to %s", field, format(*value), reason+" "+format(bound)))
			*value = bound
		}
	}
	for _, amount := range []struct {
		name           string
		request, limit *int64
		maximum        int64
		format         func(int64) string
	}{
		{"cpu", &parsed.Requests.CPU, &parsed.Limits.CPU, maximum.CPU, formatCPU},
		{"memory", &parsed.Requests.Memory, &parsed.Limits.Memory, maximum.Memory, formatBytes},
		{"disk", &parsed.Requests.Disk, &parsed.Limits.Disk, maximum.Disk, formatBytes},
	} {
		lower("limits."+amount.name, amount.limit, amount.maximum, "the project maximum of", amount.format)
		lower("requests."+amount.name, amount.request, amount.maximum, "the project maximum of", amount.format)
		lower("requests."+amount.name, amount.request, *amount.limit, "the limit of", amount.format)
	}
	return parsed, adjusted, nil
}
