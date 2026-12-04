package container

import (
	"encoding/json"
	"fmt"
	"strings"
)

// FakeInspect is what a docker that does as it is told says of the container
// `docker create` with these arguments makes: for the stand-in dockers of
// tests, which have no container to inspect. The real docker is asked the
// same in the real tests, so that the two cannot drift apart unseen.
func FakeInspect(createArgs []string) (string, error) {
	if len(createArgs) == 0 || (createArgs[0] != "create" && createArgs[0] != "run") {
		return "", fmt.Errorf("not the arguments of docker create: %v", createArgs)
	}
	type mount struct {
		Type, Source, Destination, Name string
		RW                              bool
	}
	var c struct {
		Config struct {
			User, WorkingDir, Image string
		}
		HostConfig struct {
			CapAdd, CapDrop, SecurityOpt, Binds, VolumesFrom []string
			ReadonlyRootfs, Privileged, AutoRemove           bool
			NetworkMode, PidMode, IpcMode, UTSMode           string
			UsernsMode                                       string
			Memory, PidsLimit, NanoCpus                      int64
			Devices, DeviceRequests                          []json.RawMessage
			Tmpfs                                            map[string]string
		}
		Mounts          []mount
		NetworkSettings struct {
			Networks map[string]map[string]string
		}
	}
	c.HostConfig.IpcMode = "private"
	c.HostConfig.Tmpfs = map[string]string{}
	c.HostConfig.Devices = []json.RawMessage{}
	c.NetworkSettings.Networks = map[string]map[string]string{}
	// The flags that take no value; every other flag takes the argument
	// after it.
	alone := map[string]bool{"--rm": true, "--interactive": true, "--read-only": true, "--privileged": true}
	var limits []string
	i := 1
	for ; i < len(createArgs) && strings.HasPrefix(createArgs[i], "--"); i++ {
		flag := createArgs[i]
		switch flag {
		case "--rm":
			c.HostConfig.AutoRemove = true
		case "--read-only":
			c.HostConfig.ReadonlyRootfs = true
		case "--privileged":
			c.HostConfig.Privileged = true
		}
		if alone[flag] {
			continue
		}
		if i+1 >= len(createArgs) {
			return "", fmt.Errorf("%s has no value", flag)
		}
		i++
		value := createArgs[i]
		switch flag {
		case "--network":
			c.HostConfig.NetworkMode = value
			c.NetworkSettings.Networks[value] = map[string]string{}
		case "--user":
			c.Config.User = value
		case "--workdir":
			c.Config.WorkingDir = value
		case "--cap-drop":
			c.HostConfig.CapDrop = append(c.HostConfig.CapDrop, value)
		case "--cap-add":
			c.HostConfig.CapAdd = append(c.HostConfig.CapAdd, value)
		case "--security-opt":
			c.HostConfig.SecurityOpt = append(c.HostConfig.SecurityOpt, value)
		case "--pid":
			c.HostConfig.PidMode = value
		case "--ipc":
			c.HostConfig.IpcMode = value
		case "--tmpfs":
			at, options, _ := strings.Cut(value, ":")
			c.HostConfig.Tmpfs[at] = options
		case "--memory", "--pids-limit", "--cpus":
			limits = append(limits, flag, value)
		case "--volume":
			c.HostConfig.Binds = append(c.HostConfig.Binds, value)
		case "--mount":
			m := mount{RW: true}
			for _, part := range strings.Split(value, ",") {
				key, v, _ := strings.Cut(part, "=")
				switch key {
				case "type":
					m.Type = v
				case "source":
					m.Source = v
				case "target":
					m.Destination = v
				case "readonly":
					m.RW = false
				}
			}
			if m.Type == "volume" {
				m.Name, m.Source = m.Source, "/var/lib/docker/volumes/"+m.Source+"/_data"
			}
			c.Mounts = append(c.Mounts, m)
		}
	}
	if i < len(createArgs) {
		c.Config.Image = createArgs[i]
	}
	l := limitsOf(limits)
	c.HostConfig.Memory, c.HostConfig.PidsLimit, c.HostConfig.NanoCpus = l.memory, l.pids, l.nanoCPUs
	data, err := json.Marshal([]any{c})
	return string(data), err
}
