#!/usr/bin/env python3
import datetime,hashlib,json,os,pathlib,platform,subprocess,sys,tempfile,time
D=pathlib.Path(__file__).resolve().parent;W=pathlib.Path.cwd();name=sys.argv[1]
files=subprocess.check_output(['git','diff','--name-only','HEAD^','HEAD'],text=True).splitlines()
pk=['./config','./internal/mcp','./internal/daemon','./internal/safefs','./runtime','./cmd/lcx-go']
cmds={'format':['gofmt','-l',*files],'diffcheck':['git','diff','--check','HEAD^','HEAD'],'vet':['go','vet',*pk],'build':['go','build',*pk], 'cgo0':['go','build','./cmd/lcx-go','./hostapi/...'],'linux-cross':['go','build','./cmd/lcx-go','./hostapi/...'],'windows-cross':['go','build','./cmd/lcx-go','./hostapi/...']}
args=cmds[name];priv=W.parent/('.'+W.name+'-private-raw');priv.mkdir(mode=0o700,exist_ok=True);target=D/'logs'/('34-'+name+'.json')
assert not target.exists()
go=subprocess.check_output(['go','version'],text=True).strip();mc=subprocess.check_output(['go','env','GOMODCACHE'],text=True).strip();cache=subprocess.check_output(['go','env','GOCACHE'],text=True).strip()
with tempfile.TemporaryDirectory(prefix='lc-three-build-') as h:
 env={k:os.environ[k] for k in ('PATH','TMPDIR','SDKROOT','LANG','LC_ALL') if k in os.environ};env.update(HOME=h,GOPROXY='off',GOSUMDB='off',GOTOOLCHAIN='local',GOENV='off',GOWORK='off',GOCACHE=cache,GOMODCACHE=mc,GOFLAGS='-buildvcs=false')
 if name in ('cgo0','linux-cross','windows-cross'):env['CGO_ENABLED']='0'
 if name.endswith('-cross'):env.update(GOOS=name.split('-')[0],GOARCH='amd64')
 t=time.monotonic();cp=subprocess.run(args,env=env,capture_output=True);dur=round(time.monotonic()-t,3)
raw=cp.stdout+cp.stderr;(priv/('34-'+name+'.log')).open('xb').write(raw)
ok=cp.returncode==0 and (name!='format' or not cp.stdout.strip());j={'check':name,'source':subprocess.check_output(['git','rev-parse','HEAD'],text=True).strip(),'tree':subprocess.check_output(['git','rev-parse','HEAD^{tree}'],text=True).strip(),'nativeRunner':platform.system()+'/'+platform.machine(),'go':go,'command':args,'envOverrides':{k:env[k] for k in ('GOOS','GOARCH','CGO_ENABLED') if k in env},'exitCode':cp.returncode,'okay':ok,'seconds':dur,'rawSHA256':hashlib.sha256(raw).hexdigest(),'emptyOutput':not raw}
target.open('xb').write((json.dumps(j,indent=2)+'\n').encode());print(name,cp.returncode,ok,dur)
if not ok:print(raw.decode(errors='replace')[-1200:])
sys.exit(0 if ok else 1)
