package aws

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"flashcat.cloud/categraf/inputs/tencentcloud/internal/types"
)

func (p *Provider) fetchService(ctx context.Context, svc, region string) ([]types.ServiceTarget, int, error) {
	switch svc {
	case "ec2":
		return p.discoverEC2(ctx, region)
	case "rds":
		return p.discoverRDS(ctx, region)
	case "elasticache":
		return p.discoverElastiCache(ctx, region)
	case "msk":
		return p.discoverMSK(ctx, region)
	case "elb":
		return p.discoverELB(ctx, region)
	case "cloudfront":
		return p.discoverCloudFront(ctx, region)
	case "lambda":
		return p.discoverLambda(ctx, region)
	case "globalaccelerator":
		return p.discoverGlobalAccelerator(ctx, region)
	default:
		return nil, 0, fmt.Errorf("aws: unsupported service %q for auto-discovery", svc)
	}
}

func (p *Provider) discoverEC2(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	host := fmt.Sprintf("ec2.%s.amazonaws.com", region)
	var out []types.ServiceTarget
	reqs := 0
	nextToken := ""

	for {
		form := url.Values{
			"Action":  {"DescribeInstances"},
			"Version": {"2016-11-15"},
		}
		if nextToken != "" {
			form.Set("NextToken", nextToken)
		}
		var resp struct {
			NextToken      string `xml:"nextToken"`
			ReservationSet []struct {
				Instances []struct {
					InstanceID string `xml:"instanceId"`
					State      struct {
						Name string `xml:"name"`
					} `xml:"instanceState"`
					PrivateIP string `xml:"privateIpAddress"`
					PublicIP  string `xml:"ipAddress"`
					Placement struct {
						AZ string `xml:"availabilityZone"`
					} `xml:"placement"`
					Tags []struct {
						Key   string `xml:"key"`
						Value string `xml:"value"`
					} `xml:"tagSet>item"`
				} `xml:"instancesSet>item"`
			} `xml:"reservationSet>item"`
		}
		n, err := p.client.DoQuery(ctx, "ec2", region, host, "DescribeInstances", form, &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		for _, res := range resp.ReservationSet {
			for _, ins := range res.Instances {
				if ins.InstanceID == "" || strings.EqualFold(ins.State.Name, "terminated") {
					continue
				}
				name := ins.InstanceID
				for _, tag := range ins.Tags {
					if tag.Key == "Name" && strings.TrimSpace(tag.Value) != "" {
						name = strings.TrimSpace(tag.Value)
						break
					}
				}
				out = append(out, types.ServiceTarget{
					Region:       region,
					InstanceID:   ins.InstanceID,
					InstanceName: name,
					Namespace:    "AWS/EC2",
					Dimensions:   map[string]string{"InstanceId": ins.InstanceID},
					ExtraLabels: compactMap(map[string]string{
						"private_ip": ins.PrivateIP,
						"public_ip":  ins.PublicIP,
						"zone":       ins.Placement.AZ,
					}),
				})
			}
		}
		if resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}
	return out, reqs, nil
}

func (p *Provider) discoverRDS(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	host := fmt.Sprintf("rds.%s.amazonaws.com", region)
	var out []types.ServiceTarget
	reqs := 0
	marker := ""

	for {
		form := url.Values{
			"Action":  {"DescribeDBInstances"},
			"Version": {"2014-10-31"},
		}
		if marker != "" {
			form.Set("Marker", marker)
		}
		var resp struct {
			Result struct {
				Marker      string `xml:"Marker"`
				DBInstances []struct {
					Identifier    string `xml:"DBInstanceIdentifier"`
					EngineVersion string `xml:"EngineVersion"`
					AZ            string `xml:"AvailabilityZone"`
				} `xml:"DBInstances>DBInstance"`
			} `xml:"DescribeDBInstancesResult"`
		}
		n, err := p.client.DoQuery(ctx, "rds", region, host, "DescribeDBInstances", form, &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		for _, item := range resp.Result.DBInstances {
			if item.Identifier == "" {
				continue
			}
			out = append(out, types.ServiceTarget{
				Region:       region,
				InstanceID:   item.Identifier,
				InstanceName: item.Identifier,
				Namespace:    "AWS/RDS",
				Dimensions:   map[string]string{"DBInstanceIdentifier": item.Identifier},
				ExtraLabels: compactMap(map[string]string{
					"zone":           item.AZ,
					"engine_version": item.EngineVersion,
				}),
			})
		}
		if resp.Result.Marker == "" {
			break
		}
		marker = resp.Result.Marker
	}
	return out, reqs, nil
}

func (p *Provider) discoverElastiCache(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	host := fmt.Sprintf("elasticache.%s.amazonaws.com", region)
	var out []types.ServiceTarget
	reqs := 0
	marker := ""

	for {
		form := url.Values{
			"Action":  {"DescribeCacheClusters"},
			"Version": {"2015-02-02"},
		}
		if marker != "" {
			form.Set("Marker", marker)
		}
		var resp struct {
			Result struct {
				Marker   string `xml:"Marker"`
				Clusters []struct {
					ID            string `xml:"CacheClusterId"`
					EngineVersion string `xml:"EngineVersion"`
					AZ            string `xml:"PreferredAvailabilityZone"`
				} `xml:"CacheClusters>CacheCluster"`
			} `xml:"DescribeCacheClustersResult"`
		}
		n, err := p.client.DoQuery(ctx, "elasticache", region, host, "DescribeCacheClusters", form, &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		for _, item := range resp.Result.Clusters {
			if item.ID == "" {
				continue
			}
			out = append(out, types.ServiceTarget{
				Region:       region,
				InstanceID:   item.ID,
				InstanceName: item.ID,
				Namespace:    "AWS/ElastiCache",
				Dimensions:   map[string]string{"CacheClusterId": item.ID},
				ExtraLabels: compactMap(map[string]string{
					"zone":           item.AZ,
					"engine_version": item.EngineVersion,
				}),
			})
		}
		if resp.Result.Marker == "" {
			break
		}
		marker = resp.Result.Marker
	}
	return out, reqs, nil
}

func (p *Provider) discoverMSK(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	host := fmt.Sprintf("kafka.%s.amazonaws.com", region)
	var out []types.ServiceTarget
	reqs := 0
	nextToken := ""

	for {
		q := url.Values{}
		if nextToken != "" {
			q.Set("nextToken", nextToken)
		}
		var resp struct {
			NextToken       string `json:"nextToken"`
			ClusterInfoList []struct {
				ClusterName string `json:"clusterName"`
			} `json:"clusterInfoList"`
		}
		n, err := p.client.DoRESTJSON(ctx, "kafka", region, host, "/v1/clusters", q, "ListClusters", &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		for _, c := range resp.ClusterInfoList {
			if c.ClusterName == "" {
				continue
			}
			out = append(out, types.ServiceTarget{
				Region:       region,
				InstanceID:   c.ClusterName,
				InstanceName: c.ClusterName,
				Namespace:    "AWS/Kafka",
				Dimensions:   map[string]string{"Cluster Name": c.ClusterName},
			})
		}
		if resp.NextToken == "" {
			break
		}
		nextToken = resp.NextToken
	}
	return out, reqs, nil
}

func (p *Provider) discoverELB(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	host := fmt.Sprintf("elasticloadbalancing.%s.amazonaws.com", region)
	var out []types.ServiceTarget
	reqs := 0
	marker := ""

	for {
		form := url.Values{
			"Action":  {"DescribeLoadBalancers"},
			"Version": {"2015-12-01"},
		}
		if marker != "" {
			form.Set("Marker", marker)
		}
		var resp struct {
			Result struct {
				NextMarker    string `xml:"NextMarker"`
				LoadBalancers []struct {
					ARN  string `xml:"LoadBalancerArn"`
					Name string `xml:"LoadBalancerName"`
					Type string `xml:"Type"`
				} `xml:"LoadBalancers>member"`
			} `xml:"DescribeLoadBalancersResult"`
		}
		n, err := p.client.DoQuery(ctx, "elasticloadbalancing", region, host, "DescribeLoadBalancers", form, &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		for _, lb := range resp.Result.LoadBalancers {
			var ns string
			switch strings.ToLower(lb.Type) {
			case "application":
				ns = "AWS/ApplicationELB"
			case "network":
				ns = "AWS/NetworkELB"
			default:
				continue
			}
			suffix := arnAfter(lb.ARN, ":loadbalancer/")
			if suffix == "" {
				continue
			}
			out = append(out, types.ServiceTarget{
				Region:       region,
				InstanceID:   suffix,
				InstanceName: nonEmpty(lb.Name, suffix),
				Namespace:    ns,
				Dimensions:   map[string]string{"LoadBalancer": suffix},
			})

			tgs, tn, terr := p.discoverTargetGroups(ctx, region, host, lb.ARN)
			reqs += tn
			if terr != nil {
				continue
			}
			for _, tg := range tgs {
				tgSuffix := arnSegment6(tg.ARN)
				if tgSuffix == "" {
					continue
				}
				out = append(out, types.ServiceTarget{
					Region:       region,
					InstanceID:   tgSuffix,
					InstanceName: nonEmpty(lb.Name, suffix) + "/" + nonEmpty(tg.Name, tgSuffix),
					Namespace:    ns,
					Dimensions: map[string]string{
						"LoadBalancer": suffix,
						"TargetGroup":  tgSuffix,
					},
				})
			}
		}
		if resp.Result.NextMarker == "" {
			break
		}
		marker = resp.Result.NextMarker
	}
	return out, reqs, nil
}

type targetGroupItem struct {
	ARN  string `xml:"TargetGroupArn"`
	Name string `xml:"TargetGroupName"`
}

func (p *Provider) discoverTargetGroups(ctx context.Context, region, host, lbARN string) ([]targetGroupItem, int, error) {
	var out []targetGroupItem
	reqs := 0
	marker := ""
	for {
		form := url.Values{
			"Action":          {"DescribeTargetGroups"},
			"Version":         {"2015-12-01"},
			"LoadBalancerArn": {lbARN},
		}
		if marker != "" {
			form.Set("Marker", marker)
		}
		var resp struct {
			Result struct {
				NextMarker   string            `xml:"NextMarker"`
				TargetGroups []targetGroupItem `xml:"TargetGroups>member"`
			} `xml:"DescribeTargetGroupsResult"`
		}
		n, err := p.client.DoQuery(ctx, "elasticloadbalancing", region, host, "DescribeTargetGroups", form, &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		out = append(out, resp.Result.TargetGroups...)
		if resp.Result.NextMarker == "" {
			break
		}
		marker = resp.Result.NextMarker
	}
	return out, reqs, nil
}

func (p *Provider) discoverCloudFront(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	if region == "" {
		region = "us-east-1"
	}
	var out []types.ServiceTarget
	reqs := 0
	marker := ""
	for {
		q := url.Values{}
		if marker != "" {
			q.Set("Marker", marker)
		}
		var resp struct {
			NextMarker string `xml:"NextMarker"`
			Items      []struct {
				ID         string `xml:"Id"`
				DomainName string `xml:"DomainName"`
				Comment    string `xml:"Comment"`
			} `xml:"Items>DistributionSummary"`
		}
		n, err := p.client.DoRESTXML(ctx, "cloudfront", "us-east-1", "cloudfront.amazonaws.com", "/2020-05-31/distribution", q, "ListDistributions", &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		for _, d := range resp.Items {
			if d.ID == "" {
				continue
			}
			out = append(out, types.ServiceTarget{
				Region:       region,
				InstanceID:   d.ID,
				InstanceName: nonEmpty(d.Comment, nonEmpty(d.DomainName, d.ID)),
				Namespace:    "AWS/CloudFront",
				Dimensions: map[string]string{
					"DistributionId": d.ID,
					"Region":         "Global",
				},
			})
		}
		if resp.NextMarker == "" {
			break
		}
		marker = resp.NextMarker
	}
	return out, reqs, nil
}

func (p *Provider) discoverLambda(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	host := fmt.Sprintf("lambda.%s.amazonaws.com", region)
	var out []types.ServiceTarget
	reqs := 0
	marker := ""
	for {
		q := url.Values{}
		if marker != "" {
			q.Set("Marker", marker)
		}
		var resp struct {
			NextMarker string `json:"NextMarker"`
			Functions  []struct {
				FunctionName string `json:"FunctionName"`
			} `json:"Functions"`
		}
		n, err := p.client.DoRESTJSON(ctx, "lambda", region, host, "/2015-03-31/functions/", q, "ListFunctions", &resp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		for _, fn := range resp.Functions {
			if fn.FunctionName == "" {
				continue
			}
			out = append(out, types.ServiceTarget{
				Region:       region,
				InstanceID:   fn.FunctionName,
				InstanceName: fn.FunctionName,
				Namespace:    "AWS/Lambda",
				Dimensions:   map[string]string{"FunctionName": fn.FunctionName},
			})
		}
		if resp.NextMarker == "" {
			break
		}
		marker = resp.NextMarker
	}
	return out, reqs, nil
}

func (p *Provider) discoverGlobalAccelerator(ctx context.Context, region string) ([]types.ServiceTarget, int, error) {
	const gaRegion = "us-west-2"
	const gaHost = "globalaccelerator.us-west-2.amazonaws.com"
	if region == "" {
		region = gaRegion
	}
	var out []types.ServiceTarget
	reqs := 0
	accToken := ""

	for {
		body := map[string]any{}
		if accToken != "" {
			body["NextToken"] = accToken
		}
		var accResp struct {
			NextToken    string `json:"NextToken"`
			Accelerators []struct {
				ARN  string `json:"AcceleratorArn"`
				Name string `json:"Name"`
			} `json:"Accelerators"`
		}
		n, err := p.client.DoJSONRPC(ctx, "globalaccelerator", gaRegion, gaHost, "GlobalAccelerator_V20180706.ListAccelerators", body, &accResp)
		reqs += n
		if err != nil {
			return nil, reqs, err
		}
		for _, acc := range accResp.Accelerators {
			accID := lastSlashSegment(acc.ARN)
			accName := nonEmpty(acc.Name, accID)
			if accID == "" {
				continue
			}

			lToken := ""
			for {
				lBody := map[string]any{"AcceleratorArn": acc.ARN}
				if lToken != "" {
					lBody["NextToken"] = lToken
				}
				var lResp struct {
					NextToken string `json:"NextToken"`
					Listeners []struct {
						ARN string `json:"ListenerArn"`
					} `json:"Listeners"`
				}
				ln, lerr := p.client.DoJSONRPC(ctx, "globalaccelerator", gaRegion, gaHost, "GlobalAccelerator_V20180706.ListListeners", lBody, &lResp)
				reqs += ln
				if lerr != nil {
					break
				}
				for _, listener := range lResp.Listeners {
					lID := lastSlashSegment(listener.ARN)
					if lID == "" {
						continue
					}
					lName := accName + "/" + lID
					out = append(out, types.ServiceTarget{
						Region:       region,
						InstanceID:   accID + "/" + lID,
						InstanceName: lName,
						Namespace:    "AWS/GlobalAccelerator",
						Dimensions: map[string]string{
							"Accelerator": accID,
							"Listener":    lID,
						},
					})

					egToken := ""
					for {
						egBody := map[string]any{"ListenerArn": listener.ARN}
						if egToken != "" {
							egBody["NextToken"] = egToken
						}
						var egResp struct {
							NextToken      string `json:"NextToken"`
							EndpointGroups []struct {
								EndpointGroupRegion string `json:"EndpointGroupRegion"`
							} `json:"EndpointGroups"`
						}
						en, eerr := p.client.DoJSONRPC(ctx, "globalaccelerator", gaRegion, gaHost, "GlobalAccelerator_V20180706.ListEndpointGroups", egBody, &egResp)
						reqs += en
						if eerr != nil {
							break
						}
						for _, eg := range egResp.EndpointGroups {
							if eg.EndpointGroupRegion == "" {
								continue
							}
							out = append(out, types.ServiceTarget{
								Region:       region,
								InstanceID:   accID + "/" + lID + "/" + eg.EndpointGroupRegion,
								InstanceName: lName + "/" + eg.EndpointGroupRegion,
								Namespace:    "AWS/GlobalAccelerator",
								Dimensions: map[string]string{
									"Accelerator":   accID,
									"Listener":      lID,
									"EndpointGroup": eg.EndpointGroupRegion,
								},
							})
						}
						if egResp.NextToken == "" {
							break
						}
						egToken = egResp.NextToken
					}
				}
				if lResp.NextToken == "" {
					break
				}
				lToken = lResp.NextToken
			}
		}
		if accResp.NextToken == "" {
			break
		}
		accToken = accResp.NextToken
	}
	return out, reqs, nil
}

func arnAfter(arn, marker string) string {
	idx := strings.Index(arn, marker)
	if idx < 0 {
		return ""
	}
	return arn[idx+len(marker):]
}

func arnSegment6(arn string) string {
	parts := strings.SplitN(arn, ":", 6)
	if len(parts) < 6 {
		return ""
	}
	return parts[5]
}

func lastSlashSegment(s string) string {
	idx := strings.LastIndex(s, "/")
	if idx < 0 {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(s[idx+1:])
}

func parseISO8601(raw string) time.Time {
	if t, err := time.Parse(time.RFC3339, strings.TrimSpace(raw)); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(raw)); err == nil {
		return t
	}
	return time.Time{}
}
