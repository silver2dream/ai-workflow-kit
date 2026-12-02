package container

// The container of a dispatch as awkit runs it, an agent's or the verify
// container's (design.md §5.8): what holds it is the same for both, and is
// said here once.
const (
	// AgentUser is the image's agent user (uid:gid).
	AgentUser = "1000:1000"
	// Work is where the worktree is in the container.
	Work = "/work"
	// Home is the agent user's home, a tmpfs of the container.
	Home = "/home/agent"
	// Cache is where the image's toolchains keep their caches: a lane's
	// cache volume (CacheVolume).
	Cache = "/cache"
)

// Mount is what a container mounts: a folder or file of this computer
// (bind), or a volume of docker's.
type Mount struct {
	Source, Target string
	ReadOnly       bool
	// Volume says Source is a docker volume, not a path of this computer.
	Volume bool
}

// RunSpec is a run of a container of a dispatch.
type RunSpec struct {
	// Name is the container's; Image what it runs.
	Name, Image string
	// Labels are put on the container ("key=value").
	Labels []string
	// Network is the dispatch's network, which reaches nothing but the
	// egress proxy.
	Network string
	// Mounts are what it mounts, the worktree at Work among them.
	Mounts []Mount
	// Env is what it is told; HOME is the agent user's tmpfs home.
	Env []string
	// Limits are docker's flags of what it may use.
	Limits []string
}

// RunArgs are docker's arguments of the run, the command after the image:
// the agent user with no Linux capability and no way to gain one, a
// read-only root, /tmp a tmpfs that runs what tests build, the home a
// tmpfs of the agent's, in Work, on the dispatch's network, removed when
// it ends. Standard input is kept open (--interactive) for what is given
// on it.
func RunArgs(s RunSpec, command ...string) []string {
	args := []string{"run", "--rm", "--interactive", "--name", s.Name}
	for _, label := range s.Labels {
		args = append(args, "--label", label)
	}
	args = append(args,
		"--network", s.Network,
		"--user", AgentUser,
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--read-only",
		// Tests build and run binaries in /tmp; the home holds the CLIs'
		// state of the run, and goes with the container.
		"--tmpfs", "/tmp:rw,exec,nosuid,nodev,size=2g",
		"--tmpfs", Home+":rw,nosuid,nodev,uid=1000,gid=1000,mode=0700,size=512m",
		"--workdir", Work,
	)
	args = append(args, s.Limits...)
	for _, m := range s.Mounts {
		kind := "bind"
		if m.Volume {
			kind = "volume"
		}
		spec := "type=" + kind + ",source=" + m.Source + ",target=" + m.Target
		if m.ReadOnly {
			spec += ",readonly"
		}
		args = append(args, "--mount", spec)
	}
	for _, kv := range append([]string{"HOME=" + Home}, s.Env...) {
		args = append(args, "--env", kv)
	}
	args = append(args, s.Image)
	return append(args, command...)
}
