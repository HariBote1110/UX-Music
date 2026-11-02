#include "../uxm_spike.h"
#include <assert.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

enum { THREADS=4, EACH=300, TOTAL=THREADS*EACH };
static _Atomic int accepted, completed, rejected, cancelled_count;
static _Atomic int seen[TOTAL];
static int token;
static void completion(uint64_t h,int32_t status,const char *json,size_t len,void *ctx) {
 assert(ctx==&token && h<TOTAL && json && len>0);
 assert(status>=0 && status<=2);
 assert(atomic_fetch_add(&seen[h],1)==0);
 char *copy=malloc(len+1);assert(copy);memcpy(copy,json,len);copy[len]=0;
 assert(strstr(copy,"\"kind\":") && strstr(copy,"\"requestId\":"));
 free(copy);
 if(status==UXM_CANCELLED) atomic_fetch_add(&cancelled_count,1);
 atomic_fetch_add(&completed,1);
}
static void *invoke_many(void *arg) {
 uint64_t base=(uint64_t)(size_t)arg*EACH;
 const char req[]="{\"apiMajor\":1,\"requestId\":\"00000000-0000-4000-8000-000000000001\",\"operation\":\"sleep\",\"payload\":{\"ms\":20}}";
 for(uint64_t h=base;h<base+EACH;h++) {
  int rc=uxm_invoke(req,sizeof(req)-1,h,completion,&token);
  if(rc==0) {atomic_fetch_add(&accepted,1);if(h%2==0) assert(uxm_cancel(h)==0);}
  else {assert(rc==UXM_RATE_LIMITED);atomic_fetch_add(&rejected,1);}
 }
 return NULL;
}
int main(int argc,char **argv) {
 if(argc==2 && strcmp(argv[1],"--layout")==0) {
  printf("{\"size\":%zu,\"alignment\":%zu,\"abi_version\":%zu,\"state\":%zu,\"generation\":%zu,\"sequence\":%zu,\"position_seconds\":%zu,\"duration_seconds\":%zu,\"rate\":%zu,\"observed_at_unix_nanos\":%zu}\n",
   sizeof(uxm_clock_t),_Alignof(uxm_clock_t),offsetof(uxm_clock_t,abi_version),offsetof(uxm_clock_t,state),offsetof(uxm_clock_t,generation),offsetof(uxm_clock_t,sequence),offsetof(uxm_clock_t,position_seconds),offsetof(uxm_clock_t,duration_seconds),offsetof(uxm_clock_t,rate),offsetof(uxm_clock_t,observed_at_unix_nanos));
  return 0;
 }
 assert(uxm_abi_version()==1);
 assert(uxm_read_clock(NULL)==UXM_INVALID);
 assert(uxm_invoke(NULL,0,0,completion,NULL)==UXM_INVALID);
 assert(uxm_start()==0);
 pthread_t threads[THREADS];
 for(size_t i=0;i<THREADS;i++) assert(pthread_create(&threads[i],NULL,invoke_many,(void*)i)==0);
 for(int i=0;i<THREADS;i++) assert(pthread_join(threads[i],NULL)==0);
 uxm_clock_t clock;assert(uxm_read_clock(&clock)==0 && clock.abi_version==1 && clock.sequence%2==0);
 assert(uxm_shutdown(2000)==0);
 int n=atomic_load(&completed);
 struct timespec delay={0,30000000};nanosleep(&delay,NULL);
 assert(atomic_load(&completed)==n && n==atomic_load(&accepted));
 assert(n+atomic_load(&rejected)==TOTAL && n>0 && atomic_load(&rejected)>0);
 assert(uxm_cancel(999999)==0);
 printf("C harness: accepted=%d completed=%d rejected=%d cancelled=%d; exactly-once/barrier OK\n",n,n,atomic_load(&rejected),atomic_load(&cancelled_count));
 return 0;
}
