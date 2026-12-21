// LD_PRELOAD shim: the process's clocks run FASTTIME_K times faster and its waits are shortened to match.
#define _GNU_SOURCE
#include <dlfcn.h>
#include <time.h>
#include <stdlib.h>
#include <stdint.h>
#include <sys/time.h>
#include <sys/epoll.h>
#include <sys/timerfd.h>
#include <poll.h>
#include <signal.h>
#include <pthread.h>
#include <unistd.h>
#include <errno.h>
static double K = 0;
static struct timespec base[16]; static int have[16];
static int (*o_cg)(clockid_t, struct timespec*);
static pthread_mutex_t mu = PTHREAD_MUTEX_INITIALIZER;
static void init(void){ if(K) return; const char*e=getenv("FASTTIME_K"); double k=e?atof(e):1; if(k<=0)k=1; o_cg=dlsym(RTLD_NEXT,"clock_gettime"); K=k; }
static int64_t ns(const struct timespec*t){return (int64_t)t->tv_sec*1000000000LL+t->tv_nsec;}
static void fromns(int64_t n, struct timespec*t){t->tv_sec=n/1000000000LL;t->tv_nsec=n%1000000000LL;}
static int scaled(clockid_t c){return c==CLOCK_REALTIME||c==CLOCK_MONOTONIC||c==CLOCK_MONOTONIC_RAW||c==CLOCK_REALTIME_COARSE||c==CLOCK_MONOTONIC_COARSE||c==CLOCK_BOOTTIME;}
static int grp(clockid_t c){return (c==CLOCK_REALTIME||c==CLOCK_REALTIME_COARSE)?0:1;}
static void getbase(int g){ if(!have[g]){ pthread_mutex_lock(&mu); if(!have[g]){ o_cg(g==0?CLOCK_REALTIME:CLOCK_MONOTONIC,&base[g]); have[g]=1;} pthread_mutex_unlock(&mu);} }
int clock_gettime(clockid_t c, struct timespec*ts){ init(); int r=o_cg(c,ts); if(r||!scaled(c)||K==1) return r; int g=grp(c); getbase(g); int64_t b=ns(&base[g]); int64_t d=ns(ts)-b; if(d<0)d=0; fromns(b+(int64_t)(d*K),ts); return 0; }
static void fake2real(int g,const struct timespec*f,struct timespec*r){ getbase(g); int64_t b=ns(&base[g]); int64_t d=ns(f)-b; if(d<0){*r=*f;return;} fromns(b+(int64_t)(d/K),r); }
int gettimeofday(struct timeval*tv, void*tz){ struct timespec t; clock_gettime(CLOCK_REALTIME,&t); if(tv){tv->tv_sec=t.tv_sec;tv->tv_usec=t.tv_nsec/1000;} return 0; }
time_t time(time_t*o){ struct timespec t; clock_gettime(CLOCK_REALTIME,&t); if(o)*o=t.tv_sec; return t.tv_sec; }
static int sms(int ms){ init(); if(ms<=0||K==1) return ms; int v=(int)(ms/K); return v<1?1:v; }
static void sts(const struct timespec*in, struct timespec*out){ init(); int64_t n=(int64_t)(ns(in)/K); if(n<1000 && ns(in)>0) n=1000; fromns(n,out); }
int epoll_wait(int e, struct epoll_event*ev,int m,int t){ static int(*o)(int,struct epoll_event*,int,int); if(!o)o=dlsym(RTLD_NEXT,"epoll_wait"); return o(e,ev,m,sms(t)); }
int epoll_pwait(int e, struct epoll_event*ev,int m,int t,const sigset_t*s){ static int(*o)(int,struct epoll_event*,int,int,const sigset_t*); if(!o)o=dlsym(RTLD_NEXT,"epoll_pwait"); return o(e,ev,m,sms(t),s); }
int epoll_pwait2(int e, struct epoll_event*ev,int m,const struct timespec*t,const sigset_t*s){ static int(*o)(int,struct epoll_event*,int,const struct timespec*,const sigset_t*); if(!o)o=dlsym(RTLD_NEXT,"epoll_pwait2"); struct timespec x; if(t){sts(t,&x);t=&x;} return o(e,ev,m,t,s); }
int poll(struct pollfd*f,nfds_t n,int t){ static int(*o)(struct pollfd*,nfds_t,int); if(!o)o=dlsym(RTLD_NEXT,"poll"); return o(f,n,sms(t)); }
int ppoll(struct pollfd*f,nfds_t n,const struct timespec*t,const sigset_t*s){ static int(*o)(struct pollfd*,nfds_t,const struct timespec*,const sigset_t*); if(!o)o=dlsym(RTLD_NEXT,"ppoll"); struct timespec x; if(t){sts(t,&x);t=&x;} return o(f,n,t,s); }
int nanosleep(const struct timespec*rq, struct timespec*rm){ static int(*o)(const struct timespec*,struct timespec*); if(!o)o=dlsym(RTLD_NEXT,"nanosleep"); struct timespec x; sts(rq,&x); int r=o(&x,rm); if(rm){rm->tv_sec=0;rm->tv_nsec=0;} return r; }
int clock_nanosleep(clockid_t c,int fl,const struct timespec*rq, struct timespec*rm){ static int(*o)(clockid_t,int,const struct timespec*,struct timespec*); if(!o)o=dlsym(RTLD_NEXT,"clock_nanosleep"); init(); struct timespec x; if(fl&TIMER_ABSTIME){ if(scaled(c)) fake2real(grp(c),rq,&x); else x=*rq; } else sts(rq,&x); return o(c,fl,&x,rm); }
int usleep(useconds_t u){ struct timespec t={u/1000000,(u%1000000)*1000}; return nanosleep(&t,0); }
unsigned sleep(unsigned s){ struct timespec t={s,0}; nanosleep(&t,0); return 0; }
int timerfd_settime(int fd,int fl,const struct itimerspec*n,struct itimerspec*old){ static int(*o)(int,int,const struct itimerspec*,struct itimerspec*); if(!o)o=dlsym(RTLD_NEXT,"timerfd_settime"); init(); struct itimerspec x=*n; if(ns(&n->it_value)>0){ if(fl&TFD_TIMER_ABSTIME){ fake2real(1,&n->it_value,&x.it_value);} else sts(&n->it_value,&x.it_value);} if(ns(&n->it_interval)>0) sts(&n->it_interval,&x.it_interval); return o(fd,fl,&x,old); }
int pthread_cond_timedwait(pthread_cond_t*c,pthread_mutex_t*m,const struct timespec*t){ static int(*o)(pthread_cond_t*,pthread_mutex_t*,const struct timespec*); if(!o)o=dlsym(RTLD_NEXT,"pthread_cond_timedwait"); init(); struct timespec x; /* clock unknown: pick the group whose fake now is nearer */ struct timespec fr,fm; clock_gettime(CLOCK_REALTIME,&fr); clock_gettime(CLOCK_MONOTONIC,&fm); int64_t dr=ns(t)-ns(&fr), dm=ns(t)-ns(&fm); if(dr<0)dr=-dr; if(dm<0)dm=-dm; fake2real(dr<dm?0:1,t,&x); return o(c,m,&x); }
int pthread_cond_clockwait(pthread_cond_t*c,pthread_mutex_t*m,clockid_t k,const struct timespec*t){ static int(*o)(pthread_cond_t*,pthread_mutex_t*,clockid_t,const struct timespec*); if(!o)o=dlsym(RTLD_NEXT,"pthread_cond_clockwait"); init(); struct timespec x; if(scaled(k)) fake2real(grp(k),t,&x); else x=*t; return o(c,m,k,&x); }
