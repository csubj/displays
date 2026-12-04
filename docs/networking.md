# Network path from the cluster

The deployment this repo ships for looks like this (house values from
`deploy/helm/displays/examples/hcf-values.yaml`):

```
caller (pod / LAN client)
  -> displays.hcf (Traefik ingress, 10.0.0.200)
  -> displays Service (namespace displays)
  -> displayd pod
  -> http://10.0.0.61:80 (Pixoo-64, DHCP reservation)
  -> http://10.0.0.62:80 (TC002, DHCP reservation)
```

The shape is the same for any install: one ingress (or in-cluster Service) in
front of `displayd`, and `displayd` as the only client of the panel addresses.

- The pods reach the panels over the same LAN the nodes sit on; no host
  networking, port-forward or extra route is needed. Substitute your own LAN
  range for `10.0.0.0/24`.
- The chart's NetworkPolicy fences the pod to exactly the configured panel IPs
  on port 80 plus DNS, and public HTTPS (443, RFC 1918 ranges excluded) when
  the weather loop or any bus board is configured. The weather loop calls
  Open-Meteo, and bus boards call OneBusAway
  (`api.pugetsound.onebusaway.org`). Both the
  policy and `config.json` are rendered from the `devices` value, so a moved
  reservation is one values change.
- Device addresses are LAN IPs in the install values. NetworkPolicy cannot match
  a DNS name, so hostnames (including Awtrix's `awtrixng-*.local`) are only
  useful if you also forward CoreDNS to the LAN resolver.
- The panels never connect to displayd. Every bus board frame is pushed to
  the panel, so no route from the panel VLAN to the cluster is needed.
- Bus boards need the OneBusAway key in a Secret
  (`kubectl create secret generic -n displays displays-transit --from-literal=key=<key>`).
  The chart passes it to the pod as `DISPLAYS_TRANSIT_KEY`, and the pod will
  not start bus boards without it.
- Traffic to the panels stays plain HTTP. TLS terminates at Traefik on the
  ingress side; the device hop is inside the LAN and is the only TLS boundary.

In-cluster callers can skip the ingress entirely and use the Service:
`http://displays.displays.svc.cluster.local`.

Per-panel setup and device quirks are in [`devices/`](devices/).
