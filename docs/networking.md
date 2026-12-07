# Network path from the cluster

The deployment this repo ships for looks like this (house values from
`deploy/helm/displays/examples/hcf-values.yaml`):

```
caller (pod / LAN client)
  -> displays.hcf (Traefik ingress, 10.0.0.200)
  -> displays Service (namespace displays)
  -> displayd pod
  -> http://192.168.1.225:80 (Pixoo-64, house VLAN, DHCP reservation)
  -> http://10.0.0.62:80 (TC002, DHCP reservation)

panel (Pixoo-64, with public_base_url set)
  -> http://displays.hcf/hosted/pixoo-64/<key>.gif?n=<play>
  -> Traefik "web" entrypoint (plain http, 10.0.0.200)
  -> displays Service -> displayd pod
```

The shape is the same for any install: one ingress (or in-cluster Service) in
front of `displayd`, and `displayd` as the only client of the panel addresses.

- The pods reach the panels over the LAN; no host networking, port-forward
  or extra route is needed. The house Pixoo is on the `192.168.1.0/24` house
  VLAN, which routes to the cluster's `10.0.0.0/24`. Substitute your own
  ranges.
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
- **The panel fetches from displayd only when `public_base_url` is set.**
  The weather loop and bus boards then host each animation at
  `GET /hosted/{device}/{key}.gif` and tell the panel to download it
  (`Device/PlayTFGif`). That needs a route from the panel's VLAN to the
  ingress over **plain http**: the Pixoo cannot download over TLS, so the
  ingress must serve the host on its http entrypoint without an https
  redirect (hcf-infra: `router.entrypoints: web,websecure`), and the panel's
  DNS must resolve the name. `/hosted/` needs no token and serves only GIFs
  displayd rendered itself. The NetworkPolicy is egress-only, so nothing
  changes there. If the panel does not fetch within 10 s, displayd pushes
  the frames as before and retries hosting after 10 minutes. Without
  `public_base_url`, the panels never connect to displayd.
- Bus boards need the OneBusAway key in a Secret
  (`kubectl create secret generic -n displays displays-transit --from-literal=key=<key>`).
  The chart passes it to the pod as `DISPLAYS_TRANSIT_KEY`, and the pod will
  not start bus boards without it.
- Traffic to the panels stays plain HTTP. TLS terminates at Traefik on the
  ingress side; the device hop is inside the LAN and is the only TLS boundary.

In-cluster callers can skip the ingress entirely and use the Service:
`http://displays.displays.svc.cluster.local`.

Per-panel setup and device quirks are in [`devices/`](devices/).
