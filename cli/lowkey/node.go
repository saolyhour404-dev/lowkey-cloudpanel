package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/spf13/cobra"
)

type nodeSummary struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Status          string   `json:"status"`
	PublicIP        string   `json:"public_ip"`
	PrivateIP       *string  `json:"private_ip"`
	Location        string   `json:"location"`
	AgentVersion    *string  `json:"agent_version"`
	Connected       bool     `json:"connected"`
	MaintenanceMode bool     `json:"maintenance_mode"`
	Drain           bool     `json:"drain"`
	Tags            []string `json:"tags"`
	Usage           *struct {
		CPUPercent  *float64 `json:"cpu_percent"`
		MemUsedMB   *int64   `json:"mem_used_mb"`
		MemTotalMB  *int64   `json:"mem_total_mb"`
		DiskUsedMB  *int64   `json:"disk_used_mb"`
		DiskTotalMB *int64   `json:"disk_total_mb"`
	} `json:"usage"`
}

func listNodes(client *apiClient) ([]nodeSummary, error) {
	var out struct {
		Nodes []nodeSummary `json:"nodes"`
	}
	if err := client.do("GET", "/api/v1/nodes", nil, &out); err != nil {
		return nil, err
	}
	return out.Nodes, nil
}

func resolveNode(client *apiClient, ref string) (*nodeSummary, error) {
	nodes, err := listNodes(client)
	if err != nil {
		return nil, err
	}
	for i := range nodes {
		if nodes[i].ID == ref || strings.EqualFold(nodes[i].Name, ref) {
			return &nodes[i], nil
		}
	}
	names := make([]string, 0, len(nodes))
	for _, n := range nodes {
		names = append(names, n.Name)
	}
	if len(names) == 0 {
		return nil, errors.New("no nodes are registered yet (add one in the dashboard: Infrastructure → Nodes → Add Node)")
	}
	return nil, fmt.Errorf("node %q not found (available: %s)", ref, strings.Join(names, ", "))
}

func requireClient() (*apiClient, error) {
	client := newAPIClient(loadConfig())
	if err := client.requireAuth(); err != nil {
		return nil, err
	}
	return client, nil
}

func nodeAction(client *apiClient, id, action string) error {
	var out map[string]any
	return client.do("POST", "/api/v1/nodes/"+url.PathEscape(id)+"/actions/"+action, nil, &out)
}

func cmdNode() *cobra.Command {
	node := &cobra.Command{Use: "node", Short: "Manage worker nodes through the Control Plane API"}

	list := &cobra.Command{
		Use:   "list",
		Short: "List nodes",
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := requireClient()
			if err != nil {
				return err
			}
			nodes, err := listNodes(client)
			if err != nil {
				return err
			}
			if len(nodes) == 0 {
				fmt.Println("No nodes registered.")
				return nil
			}
			fmt.Printf("%-24s %-12s %-16s %-16s %-9s %s\n", "NAME", "STATUS", "PUBLIC IP", "LOCATION", "AGENT", "FLAGS")
			for _, n := range nodes {
				flags := []string{}
				if n.MaintenanceMode {
					flags = append(flags, "maintenance")
				}
				if n.Drain {
					flags = append(flags, "drain")
				}
				fmt.Printf("%-24s %-12s %-16s %-16s %-9s %s\n", truncate(n.Name, 24), n.Status, n.PublicIP, truncate(firstNonEmptyStr(n.Location, "-"), 16), firstNonEmptyStr(deref(n.AgentVersion), "-"), firstNonEmptyStr(strings.Join(flags, ","), "-"))
			}
			return nil
		},
	}

	status := &cobra.Command{
		Use:   "status <node>",
		Short: "Show node status, resources and proxy state",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := requireClient()
			if err != nil {
				return err
			}
			n, err := resolveNode(client, args[0])
			if err != nil {
				return err
			}
			var detail struct {
				Node struct {
					ID        string          `json:"id"`
					Name      string          `json:"name"`
					Status    string          `json:"status"`
					PublicIP  string          `json:"public_ip"`
					PrivateIP *string         `json:"private_ip"`
					Location  string          `json:"location"`
					OSInfo    *string         `json:"os_info"`
					Arch      *string         `json:"arch"`
					AgentVer  *string         `json:"agent_version"`
					Docker    *string         `json:"docker_version"`
					Connected bool            `json:"connected"`
					Tags      []string        `json:"tags"`
					Labels    json.RawMessage `json:"labels"`
					LastBeat  *string         `json:"last_heartbeat_at"`
				} `json:"node"`
				Proxy *struct {
					Status    string `json:"status"`
					UpdatedAt string `json:"updated_at"`
				} `json:"proxy"`
				Applications []any `json:"applications"`
				Databases    []any `json:"databases"`
			}
			if err := client.do("GET", "/api/v1/nodes/"+n.ID, nil, &detail); err != nil {
				return err
			}
			fmt.Printf("Node:        %s (%s)\n", detail.Node.Name, detail.Node.ID)
			fmt.Printf("Status:      %s (agent connected: %v)\n", detail.Node.Status, detail.Node.Connected)
			fmt.Printf("Address:     %s", detail.Node.PublicIP)
			if detail.Node.PrivateIP != nil && *detail.Node.PrivateIP != "" {
				fmt.Printf(" (private %s)", *detail.Node.PrivateIP)
			}
			fmt.Println()
			fmt.Printf("System:      %s %s, Docker %s, agent %s\n", firstNonEmptyStr(deref(detail.Node.OSInfo), "unknown"), firstNonEmptyStr(deref(detail.Node.Arch), ""), firstNonEmptyStr(deref(detail.Node.Docker), "-"), firstNonEmptyStr(deref(detail.Node.AgentVer), "-"))
			if n.Usage != nil {
				fmt.Printf("Usage:       CPU %.1f%% · RAM %d/%d MB · Disk %d/%d MB\n",
					valF(n.Usage.CPUPercent), valI64(n.Usage.MemUsedMB), valI64(n.Usage.MemTotalMB), valI64(n.Usage.DiskUsedMB), valI64(n.Usage.DiskTotalMB))
			}
			if detail.Proxy != nil {
				fmt.Printf("Proxy:       %s\n", detail.Proxy.Status)
			}
			fmt.Printf("Workloads:   %d application(s), %d database(s)\n", len(detail.Applications), len(detail.Databases))
			return nil
		},
	}

	inspect := &cobra.Command{
		Use:   "inspect <node>",
		Short: "Run a live inspection through the node agent (host info, proxy status, containers)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := requireClient()
			if err != nil {
				return err
			}
			n, err := resolveNode(client, args[0])
			if err != nil {
				return err
			}
			var out map[string]any
			if err := client.do("POST", "/api/v1/nodes/"+n.ID+"/actions/inspect", nil, &out); err != nil {
				return err
			}
			printJSON(out)
			return nil
		},
	}

	simpleAction := func(use, short, action, successMsg string) *cobra.Command {
		return &cobra.Command{
			Use:   use,
			Short: short,
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				client, err := requireClient()
				if err != nil {
					return err
				}
				n, err := resolveNode(client, args[0])
				if err != nil {
					return err
				}
				if err := nodeAction(client, n.ID, action); err != nil {
					return err
				}
				fmt.Printf("%s: %s\n", n.Name, successMsg)
				return nil
			},
		}
	}

	maintenance := &cobra.Command{
		Use:   "maintenance <node> <on|off>",
		Short: "Enable or disable maintenance mode (new deployments are not scheduled)",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := requireClient()
			if err != nil {
				return err
			}
			n, err := resolveNode(client, args[0])
			if err != nil {
				return err
			}
			var action string
			switch strings.ToLower(args[1]) {
			case "on":
				action = "maintenance-on"
			case "off":
				action = "maintenance-off"
			default:
				return errors.New("usage: lowkey node maintenance <node> <on|off>")
			}
			if err := nodeAction(client, n.ID, action); err != nil {
				return err
			}
			fmt.Printf("%s: maintenance %s\n", n.Name, args[1])
			return nil
		},
	}

	var yesRevoke, yesRemove bool
	revoke := &cobra.Command{
		Use:   "revoke <node>",
		Short: "Revoke all node certificates and disconnect the agent",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := requireClient()
			if err != nil {
				return err
			}
			n, err := resolveNode(client, args[0])
			if err != nil {
				return err
			}
			if !yesRevoke && !confirm("Revoke all credentials for "+n.Name+"? The agent will be disconnected until re-enrolled.") {
				return errors.New("cancelled")
			}
			var out struct {
				Revoked int `json:"revoked"`
			}
			if err := client.do("POST", "/api/v1/nodes/"+n.ID+"/actions/revoke-credentials", nil, &out); err != nil {
				return err
			}
			fmt.Printf("%s: %d credential(s) revoked.\n", n.Name, out.Revoked)
			return nil
		},
	}
	revoke.Flags().BoolVarP(&yesRevoke, "yes", "y", false, "skip confirmation")

	remove := &cobra.Command{
		Use:   "remove <node>",
		Short: "Remove a node from the platform (never deletes workloads or data on the host)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := requireClient()
			if err != nil {
				return err
			}
			n, err := resolveNode(client, args[0])
			if err != nil {
				return err
			}
			if !yesRemove {
				if !confirm("Remove node " + n.Name + " from the platform? Containers and data on the host are NOT deleted.") {
					return errors.New("cancelled")
				}
			}
			var out map[string]any
			if err := client.do("DELETE", "/api/v1/nodes/"+n.ID+"?confirm="+url.QueryEscape(n.Name), nil, &out); err != nil {
				return err
			}
			fmt.Printf("%s removed from the platform. %v\n", n.Name, out["note"])
			return nil
		},
	}
	remove.Flags().BoolVarP(&yesRemove, "yes", "y", false, "skip confirmation")

	token := &cobra.Command{
		Use:   "token <node>",
		Short: "Generate a short-lived, single-use enrollment command for a node",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := requireClient()
			if err != nil {
				return err
			}
			n, err := resolveNode(client, args[0])
			if err != nil {
				return err
			}
			var out struct {
				InstallCommand string `json:"install_command"`
				ExpiresAt      string `json:"expires_at"`
			}
			if err := client.do("POST", "/api/v1/nodes/"+n.ID+"/enrollment-token", nil, &out); err != nil {
				return err
			}
			fmt.Printf("Run this on %s before %s (single use):\n\n  %s\n\n", n.Name, out.ExpiresAt, out.InstallCommand)
			return nil
		},
	}

	node.AddCommand(list, status, inspect,
		simpleAction("restart <node>", "Restart the lowkey-agent service on a node", "restart-agent", "agent restart requested"),
		simpleAction("disable <node>", "Disable a node (agent connections are rejected)", "disable", "disabled"),
		simpleAction("enable <node>", "Enable a previously disabled node", "enable", "enabled"),
		simpleAction("drain <node>", "Drain a node (no new workloads are scheduled)", "drain", "draining"),
		simpleAction("undrain <node>", "Resume scheduling on a drained node", "undrain", "scheduling resumed"),
		simpleAction("sync-proxy <node>", "Re-render and apply the reverse proxy configuration", "sync-proxy", "proxy configuration applied"),
		maintenance, revoke, remove, token)
	return node
}

func valF(p *float64) float64 {
	if p == nil {
		return 0
	}
	return *p
}

func valI64(p *int64) int64 {
	if p == nil {
		return 0
	}
	return *p
}
