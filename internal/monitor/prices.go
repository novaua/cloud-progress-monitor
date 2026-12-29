package monitor

import "github.com/novaua/cloud-progress-monitor/internal/oci"

// ShapePrice is in USD per hour. PerInstance is for shapes with one price.
type ShapePrice struct {
	OCPU        float64 `json:"ocpu"`
	MemoryGB    float64 `json:"memoryGB"`
	PerInstance float64 `json:"perInstance,omitempty"`
}

// Prices are list prices in USD.
type Prices struct {
	Shapes          map[string]ShapePrice `json:"shapes"`
	WindowsOCPU     float64               `json:"windowsOCPU"`    // per OCPU and hour
	DiskGBMonth     float64               `json:"diskGBMonth"`    // per GB and month
	DiskVPUPerMonth float64               `json:"diskVPUGBMonth"` // per VPU, GB and month
}

const hoursPerMonth = 30 * 24

// DefaultPrices are Oracle's pay-as-you-go list prices of 2026-12-10.
func DefaultPrices() Prices {
	return Prices{
		Shapes: map[string]ShapePrice{
			"VM.Standard.E2.1.Micro": {}, // always free
			"VM.Standard.E3.Flex":    {OCPU: 0.025, MemoryGB: 0.0015},
			"VM.Standard.E4.Flex":    {OCPU: 0.025, MemoryGB: 0.0015},
			"VM.Standard.E5.Flex":    {OCPU: 0.03, MemoryGB: 0.002},
			"VM.Standard.E6.Flex":    {OCPU: 0.03, MemoryGB: 0.002},
			"VM.Standard3.Flex":      {OCPU: 0.04, MemoryGB: 0.0015},
		},
		WindowsOCPU:     0.092,
		DiskGBMonth:     0.0255,
		DiskVPUPerMonth: 0.0017,
	}
}

// hourly is the price of running (without the disk) and of the boot volume.
// The free allowances of an account aren't taken off.
func (p Prices) hourly(i oci.Instance, os string, disk oci.BootVolume) (compute, diskCost float64, known bool) {
	s, known := p.Shapes[i.Shape]
	compute = s.PerInstance + s.OCPU*i.ShapeConfig.OCPUs + s.MemoryGB*i.ShapeConfig.MemoryGB
	if os == "Windows" {
		compute += p.WindowsOCPU * i.ShapeConfig.OCPUs
	}
	return compute, p.disk(disk.SizeGB, disk.VPUPerGB), known
}

// disk is the price of a disk of any kind for an hour.
func (p Prices) disk(sizeGB, vpuPerGB float64) float64 {
	return sizeGB * (p.DiskGBMonth + p.DiskVPUPerMonth*vpuPerGB) / hoursPerMonth
}

// PerDay is the price of a machine for 24 h, running and stopped.
func (p Prices) PerDay(shape, os string, ocpus, memoryGB, diskGB, vpuPerGB int) (run, stopped float64, known bool) {
	i := oci.Instance{Shape: shape}
	i.ShapeConfig.OCPUs, i.ShapeConfig.MemoryGB = float64(ocpus), float64(memoryGB)
	c, d, known := p.hourly(i, os, oci.BootVolume{SizeGB: float64(diskGB), VPUPerGB: float64(vpuPerGB)})
	return (c + d) * 24, d * 24, known
}
