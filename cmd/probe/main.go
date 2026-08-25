package main

import (
    "bytes"
    "embed"
    "encoding/json"
    "fmt"
    "io"
    "log"
    "net/http"
    "os"
    "path/filepath"
    "strconv"
    "strings"
    "sync"
    "syscall"
    "time"
)

//go:embed web/*
var webFS embed.FS

type Config struct {
    Name             string
    Listen           string
    GatusURL         string
    GatusEndpointKey string
    GatusToken       string
    Interval         time.Duration
}

type Metrics struct {
    Name        string  `json:"name"`
    Hostname    string  `json:"hostname"`
    OS          string  `json:"os"`
    Arch        string  `json:"arch"`
    Uptime      float64 `json:"uptime_seconds"`
    Load1       float64 `json:"load1"`
    Load5       float64 `json:"load5"`
    Load15      float64 `json:"load15"`
    CPUPercent  float64 `json:"cpu_percent"`
    MemTotal    uint64  `json:"mem_total_bytes"`
    MemUsed     uint64  `json:"mem_used_bytes"`
    MemPercent  float64 `json:"mem_percent"`
    DiskTotal   uint64  `json:"disk_total_bytes"`
    DiskUsed    uint64  `json:"disk_used_bytes"`
    DiskPercent float64 `json:"disk_percent"`
    Timestamp   int64   `json:"timestamp"`
}

type State struct {
    mu sync.RWMutex
    m  Metrics
}

func main() {
    cfg := loadConfig()
    hostname, _ := os.Hostname()
    log.Printf("gatus-probe starting: name=%s host=%s listen=%s interval=%s", cfg.Name, hostname, cfg.Listen, cfg.Interval)

    state := &State{m: Metrics{Name: cfg.Name, Hostname: hostname, OS: "linux", Arch: "unknown"}}
    mux := http.NewServeMux()
    mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
        w.Header().Set("Content-Type", "application/json")
        io.WriteString(w, `{"status":"UP"}`)
    })
    mux.HandleFunc("/api/metrics", func(w http.ResponseWriter, _ *http.Request) {
        state.mu.RLock(); defer state.mu.RUnlock()
        w.Header().Set("Content-Type", "application/json; charset=utf-8")
        _ = json.NewEncoder(w).Encode(state.m)
    })
    mux.Handle("/", http.FileServer(http.FS(webFS)))

    go func() {
        if err := http.ListenAndServe(cfg.Listen, mux); err != nil {
            log.Fatal(err)
        }
    }()

    tick := time.NewTicker(cfg.Interval)
    defer tick.Stop()
    for {
        m, err := collectMetrics(cfg.Name)
        if err != nil {
            log.Printf("collect metrics: %v", err)
        } else {
            state.mu.Lock(); state.m = m; state.mu.Unlock()
            if cfg.GatusURL != "" && cfg.GatusEndpointKey != "" && cfg.GatusToken != "" {
                if err := pushGatus(cfg, m); err != nil {
                    log.Printf("push gatus: %v", err)
                }
            }
        }
        <-tick.C
    }
}

func loadConfig() Config {
    interval := 30 * time.Second
    if v := os.Getenv("INTERVAL"); v != "" {
        if d, err := time.ParseDuration(v); err == nil { interval = d }
    }
    name := os.Getenv("PROBE_NAME")
    if name == "" { name, _ = os.Hostname() }
    listen := os.Getenv("LISTEN")
    if listen == "" { listen = "127.0.0.1:9090" }
    return Config{
        Name: name,
        Listen: listen,
        GatusURL: strings.TrimRight(os.Getenv("GATUS_URL"), "/"),
        GatusEndpointKey: strings.Trim(os.Getenv("GATUS_ENDPOINT_KEY"), "/"),
        GatusToken: os.Getenv("GATUS_TOKEN"),
        Interval: interval,
    }
}

func collectMetrics(name string) (Metrics, error) {
    hostname, _ := os.Hostname()
    load1, load5, load15 := readLoad()
    cpu, err := cpuUsage()
    if err != nil { return Metrics{}, err }
    totalMem, usedMem, memPct, err := memoryUsage()
    if err != nil { return Metrics{}, err }
    totalDisk, usedDisk, diskPct, err := diskUsage("/")
    if err != nil { return Metrics{}, err }
    up, _ := readFloat("/proc/uptime")
    return Metrics{
        Name: name, Hostname: hostname, OS: "linux", Arch: runtimeArch(),
        Uptime: up, Load1: load1, Load5: load5, Load15: load15,
        CPUPercent: cpu, MemTotal: totalMem, MemUsed: usedMem, MemPercent: memPct,
        DiskTotal: totalDisk, DiskUsed: usedDisk, DiskPercent: diskPct,
        Timestamp: time.Now().Unix(),
    }, nil
}

func runtimeArch() string {
    data, err := os.ReadFile("/proc/sys/kernel/arch"); if err == nil && len(data) > 0 { return strings.TrimSpace(string(data)) }
    return os.Getenv("ARCH")
}

func readLoad() (float64, float64, float64) {
    b, err := os.ReadFile("/proc/loadavg"); if err != nil { return 0,0,0 }
    f := strings.Fields(string(b)); if len(f) < 3 { return 0,0,0 }
    a,_ := strconv.ParseFloat(f[0],64); c,_ := strconv.ParseFloat(f[1],64); d,_ := strconv.ParseFloat(f[2],64)
    return a,c,d
}

func readFloat(path string) (float64, error) {
    b, err := os.ReadFile(path); if err != nil { return 0,err }
    f := strings.Fields(string(b)); if len(f)==0 { return 0,fmt.Errorf("empty %s",path) }
    return strconv.ParseFloat(f[0],64)
}

func cpuUsage() (float64, error) {
    a, err := readCPUStat(); if err != nil { return 0,err }
    time.Sleep(350 * time.Millisecond)
    b, err := readCPUStat(); if err != nil { return 0,err }
    totalDelta := b.total - a.total
    idleDelta := b.idle - a.idle
    if totalDelta <= 0 { return 0,nil }
    return float64(totalDelta-idleDelta) * 100 / float64(totalDelta), nil
}

type cpuStat struct { total, idle uint64 }
func readCPUStat() (cpuStat,error) {
    b,err:=os.ReadFile("/proc/stat"); if err!=nil{return cpuStat{},err}
    for _, line := range strings.Split(string(b), "\n") {
        f:=strings.Fields(line); if len(f)>=5 && f[0]=="cpu" {
            var n [10]uint64
            for i:=1;i<len(f) && i<=10;i++ { n[i-1],_ = strconv.ParseUint(f[i],10,64) }
            total:=uint64(0); for i:=0;i<10;i++ { total+=n[i] }
            return cpuStat{total:total,idle:n[3]+n[4]},nil
        }
    }
    return cpuStat{},fmt.Errorf("cpu stat not found")
}

func memoryUsage() (uint64,uint64,float64,error) {
    b,err:=os.ReadFile("/proc/meminfo"); if err!=nil{return 0,0,0,err}
    vals:=map[string]uint64{}
    for _,line:=range strings.Split(string(b),"\n") {
        f:=strings.Fields(line); if len(f)>=2 { v,e:=strconv.ParseUint(f[1],10,64); if e==nil { vals[strings.TrimSuffix(f[0],":")]=v*1024 } }
    }
    total:=vals["MemTotal"]; avail:=vals["MemAvailable"]; if total==0{return 0,0,0,fmt.Errorf("meminfo invalid")}
    used:=total-avail; return total,used,float64(used)*100/float64(total),nil
}

func diskUsage(path string)(uint64,uint64,float64,error){
    var st syscall.Statfs_t; if err:=syscall.Statfs(path,&st);err!=nil{return 0,0,0,err}
    total:=st.Blocks*uint64(st.Bsize); free:=st.Bavail*uint64(st.Bsize); used:=total-free
    pct:=0.0; if total>0 { pct=float64(used)*100/float64(total) }
    return total,used,pct,nil
}

func pushGatus(cfg Config, m Metrics) error {
    success := m.CPUPercent < 95 && m.MemPercent < 95 && m.DiskPercent < 95
    url := fmt.Sprintf("%s/api/v1/endpoints/%s/external?success=%t&duration=1ms", cfg.GatusURL, cfg.GatusEndpointKey, success)
    req, err := http.NewRequest(http.MethodPost,url,bytes.NewReader(nil)); if err!=nil{return err}
    req.Header.Set("Authorization","Bearer "+cfg.GatusToken)
    client:=&http.Client{Timeout:5*time.Second}
    resp,err:=client.Do(req); if err!=nil{return err}; defer resp.Body.Close()
    if resp.StatusCode/100 != 2 { body,_:=io.ReadAll(io.LimitReader(resp.Body,4096)); return fmt.Errorf("gatus returned %s: %s",resp.Status,string(body)) }
    return nil
}

// Avoid unused import when building on older toolchains where filepath is optimized differently.
var _ = filepath.Separator
