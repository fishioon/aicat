package app

import (
	"context"
	"errors"
	"net"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fishioon/aicat/internal/certificate"
	"github.com/fishioon/aicat/internal/config"
	"github.com/fishioon/aicat/internal/listenaddr"
	"github.com/fishioon/aicat/internal/systemproxy"
)

type connection struct {
	mu                    sync.Mutex
	proxy                 *systemproxy.Manager
	home, addr, savedAddr string
	authority             *certificate.Authority
	disconnect            func()
	desired, closing      bool
	problem               string
}

func errorText(err error) string {
	if err != nil {
		return err.Error()
	}
	return ""
}

func (c *connection) withOpen(fn func() error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return errors.New("应用正在退出")
	}
	return fn()
}

func (c *connection) startup() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		c.problem = "网关已停止"
		return
	}
	if err := c.proxy.Restore(); err != nil {
		c.problem = err.Error()
		return
	}
	if c.desired {
		c.problem = errorText(c.proxy.Enable(listenaddr.ClientAddress(c.addr)))
	}
}

func (c *connection) set(enabled bool) error {
	return c.withOpen(func() error {
		if err := config.SetSystemProxyEnabled(c.home, enabled); err != nil {
			return err
		}
		c.desired = enabled
		var err error
		if enabled {
			err = c.proxy.Enable(listenaddr.ClientAddress(c.addr))
		} else {
			err = c.proxy.Restore()
		}
		c.problem = errorText(err)
		return err
	})
}

func (c *connection) status() systemproxy.Status {
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.proxy.Status()
	if c.problem != "" {
		s.Problem, s.Recovery = c.problem, true
	}
	return s
}

func (c *connection) prepareQuit() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.proxy.Status().OwnedElsewhere {
		if err := c.proxy.Restore(); err != nil {
			c.problem = err.Error()
			return err
		}
	}
	c.closing = true
	return nil
}

func (c *connection) inspect(ctx context.Context) (certificate.Status, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.inspectLocked(ctx)
}

func (c *connection) inspectLocked(ctx context.Context) (certificate.Status, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return c.authority.Inspect(ctx)
}

func (c *connection) install(ctx context.Context) error {
	return c.withOpen(func() error {
		s, err := c.inspectLocked(ctx)
		if err != nil {
			return err
		}
		if s.PendingDeletion {
			return errors.New("请先完成根证书删除，再重新安装")
		}
		if !s.Exists {
			if err = c.authority.Create(); err != nil {
				return err
			}
		}
		if s.Expired {
			return errors.New("本机证书已过期")
		}
		return certificate.Install(ctx, c.authority.PublicPath())
	})
}

func (c *connection) deleteCertificate(ctx context.Context) error {
	return c.withOpen(func() error { return c.authority.Delete(ctx, c.disconnect) })
}

func (c *connection) exportCertificate(path string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.authority.Export(path)
}

func (c *connection) checkListener(address string) error {
	if err := listenaddr.Validate(address); err != nil {
		return err
	}
	if listenaddr.Overlaps(c.addr, address) {
		return nil
	}
	probe, err := net.Listen("tcp", address)
	if err != nil {
		return err
	}
	return probe.Close()
}

type interception struct {
	mu       sync.RWMutex
	save     sync.Mutex
	home     string
	hosts    map[string]bool
	suffixes map[string]bool
}

func newInterception(home string, hosts []string) *interception {
	p := &interception{home: home, hosts: map[string]bool{}, suffixes: map[string]bool{}}
	for _, host := range hosts {
		p.put(config.Host(host), true)
	}
	return p
}

func (p *interception) put(entry string, enabled bool) {
	entries, key := p.hosts, entry
	if strings.HasPrefix(entry, "*.") {
		entries, key = p.suffixes, entry[1:]
	}
	if enabled {
		entries[key] = true
	} else {
		delete(entries, key)
	}
}

func (p *interception) enabled(host string) bool {
	host = config.Host(host)
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.hosts[host] {
		return true
	}
	if len(p.suffixes) == 0 || net.ParseIP(host) != nil {
		return false
	}
	for i := strings.IndexByte(host, '.'); i > 0; {
		if p.suffixes[host[i:]] {
			return true
		}
		next := strings.IndexByte(host[i+1:], '.')
		if next < 0 {
			break
		}
		i += next + 1
	}
	return false
}

func (p *interception) shouldIntercept(r *http.Request) bool { return p.enabled(r.Host) }

func (p *interception) list() []string {
	p.mu.RLock()
	defer p.mu.RUnlock()
	result := make([]string, 0, len(p.hosts)+len(p.suffixes))
	for h := range p.hosts {
		result = append(result, h)
	}
	for suffix := range p.suffixes {
		result = append(result, "*"+suffix)
	}
	sort.Strings(result)
	return result
}

func (p *interception) set(host string, enabled bool) error {
	p.save.Lock()
	defer p.save.Unlock()
	host, err := config.InterceptHost(host)
	if err != nil {
		return err
	}
	p.mu.RLock()
	var current bool
	if strings.HasPrefix(host, "*.") {
		current = p.suffixes[host[1:]]
	} else {
		current = p.hosts[host]
	}
	p.mu.RUnlock()
	if current == enabled {
		return nil
	}
	if err := config.SetInterceptEnabled(p.home, host, enabled); err != nil {
		return err
	}
	p.mu.Lock()
	p.put(host, enabled)
	p.mu.Unlock()
	return nil
}
