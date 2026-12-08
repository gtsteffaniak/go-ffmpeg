package platform

import "fmt"

// FFmpegHWDeviceInit returns ffmpeg arguments before -i to pin a backend to choice's adapter/render node.
func FFmpegHWDeviceInit(backend string, choice GPUChoice, plat Info) []string {
	pinned := choice.DeviceID != "" || choice.Name != ""
	switch backend {
	case "nvenc":
		return nil
	case "amf", "d3d11va":
		if plat.OS == "windows" && pinned {
			idx := choice.DXGIIndex
			return []string{
				"-init_hw_device", fmt.Sprintf("d3d11va=dx:%d", idx),
				"-filter_hw_device", "dx",
			}
		}
	case "qsv":
		if plat.OS == "windows" && pinned {
			return []string{
				"-init_hw_device", fmt.Sprintf("qsv=hw,child_device=%d", choice.DXGIIndex),
				"-filter_hw_device", "hw",
			}
		}
	case "vaapi":
		dev := choice.RenderDevice
		if dev == "" && plat.Details != nil {
			dev = plat.Details["render_device"]
		}
		if dev != "" {
			return []string{
				"-init_hw_device", "vaapi=va:" + dev,
				"-filter_hw_device", "va",
			}
		}
	case "vulkan":
		return FFmpegVulkanDeviceInit(choice, plat)
	}
	return nil
}

// FFmpegVulkanHWInit returns ffmpeg -init_hw_device lines for Vulkan (no -filter_hw_device).
// Use before -i for Vulkan decode, or prepend to post-input filter args when Vulkan is
// encode-only. On Linux a DRM render node is opened first and Vulkan is derived (vk@dr).
func FFmpegVulkanHWInit(choice GPUChoice, plat Info) []string {
	dev := choice.RenderDevice
	if dev == "" && plat.Details != nil {
		dev = plat.Details["render_device"]
	}
	if plat.OS == "linux" && dev != "" {
		return []string{
			"-init_hw_device", "drm=dr:" + dev,
			"-init_hw_device", "vulkan=vk@dr",
		}
	}
	if plat.OS == "windows" && (choice.DeviceID != "" || choice.Name != "") {
		return []string{
			"-init_hw_device", fmt.Sprintf("vulkan=vk:%d", choice.DXGIIndex),
		}
	}
	return []string{"-init_hw_device", "vulkan=vk"}
}

// FFmpegVulkanDeviceInit returns init plus -filter_hw_device for standalone smoke encodes.
func FFmpegVulkanDeviceInit(choice GPUChoice, plat Info) []string {
	args := FFmpegVulkanHWInit(choice, plat)
	return append(args, "-filter_hw_device", "vk")
}

// FFmpegEncoderDeviceArgs returns encoder-scoped device arguments (after -i, before -c:v).
func FFmpegEncoderDeviceArgs(backend string, choice GPUChoice, plat Info) []string {
	switch backend {
	case "nvenc":
		if choice.Pinning.NVENC != "" || choice.Pinning.CUDA != "" {
			return []string{"-gpu", fmt.Sprintf("%d", choice.CUDAIndex)}
		}
	}
	return nil
}
