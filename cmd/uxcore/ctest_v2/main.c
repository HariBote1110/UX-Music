#define _POSIX_C_SOURCE 200809L
#include "uxcore_v2.h"
#include <assert.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

enum { THREADS=4, EACH=300, TOTAL=THREADS*EACH, DIALOG_HANDLE=TOTAL };
static _Atomic int accepted, completed, rejected, release_callbacks, opened, dialog_completed;
static _Atomic int seen[TOTAL+1];
static int token;
static void delay(void) { struct timespec d={0,1000000}; nanosleep(&d,NULL); }
static void completion(const uxm_completion_t *v,void *ctx) {
 assert(ctx==&token && v->requestHandle<=TOTAL && v->json && v->length>0);
 assert(v->abiVersion==UXM_ABI_VERSION && v->structSize==sizeof(*v));
 assert(atomic_fetch_add(&seen[v->requestHandle],1)==0);
 char *copy=malloc(v->length+1); assert(copy); memcpy(copy,v->json,v->length); copy[v->length]=0;
 assert(strstr(copy,"\"ok\":") && strstr(copy,"\"requestId\":"));
 if(v->requestHandle==DIALOG_HANDLE) {
  assert(v->status==UXM_CANCELLED && strstr(copy,"\"code\":\"cancelled\""));
  atomic_store(&dialog_completed,1);
 } else {
  while(!atomic_load(&release_callbacks)) delay();
  atomic_fetch_add(&completed,1);
 }
 free(copy);
}
static void dialog(const uxm_dialog_t *v,void *ctx) {
 assert(ctx==&token && v->requestHandle==DIALOG_HANDLE);
 if(v->action==UXM_DIALOG_OPEN) atomic_store(&opened,1);
 else assert(v->action==UXM_DIALOG_CLOSE);
}
static void *invoke_many(void *arg) {
 uint64_t base=(uint64_t)(size_t)arg*EACH;
 for(uint64_t h=base;h<base+EACH;h++) {
  char req[180]; int n=snprintf(req,sizeof(req),"{\"requestId\":\"c-%llu\",\"operationId\":\"getIdentity\",\"input\":{}}",(unsigned long long)h);
  int rc=uxm_invoke((const uint8_t *)req,(uint64_t)n,h);
  if(rc==UXM_OK) {atomic_fetch_add(&accepted,1); if(h%2==0) assert(uxm_cancel(h)==UXM_OK);}
  else {assert(rc==UXM_RATE_LIMITED);atomic_fetch_add(&rejected,1);}
 }
 return NULL;
}
int main(void) {
 assert(uxm_abi_version()==1);
 assert(uxm_read_clock(NULL)==UXM_INVALID);
 assert(uxm_v2_start_gui(NULL,0)==UXM_OK);
 assert(uxm_set_completion_handler(completion,&token)==UXM_OK);
 assert(uxm_v2_set_dialog_handler(dialog,&token)==UXM_OK);
 const char request[]="{\"requestId\":\"dialog\",\"operationId\":\"selectLocalFiles\",\"input\":{\"body\":{\"kind\":\"file\",\"purpose\":\"import\"}}}";
 assert(uxm_invoke((const uint8_t *)request,sizeof(request)-1,DIALOG_HANDLE)==UXM_OK);
 for(int i=0;i<5000&&!atomic_load(&opened);i++) delay();
 assert(atomic_load(&opened)); assert(uxm_cancel(DIALOG_HANDLE)==UXM_OK);
 for(int i=0;i<5000&&!atomic_load(&dialog_completed);i++) delay();
 assert(atomic_load(&dialog_completed));
 const char late[]="{\"cancelled\":false,\"grants\":[]}";
 assert(uxm_v2_dialog_result(DIALOG_HANDLE,(const uint8_t *)late,sizeof(late)-1)==UXM_INVALID);
 assert(uxm_cancel(DIALOG_HANDLE)==UXM_OK);
 pthread_t threads[THREADS];
 for(size_t i=0;i<THREADS;i++) assert(pthread_create(&threads[i],NULL,invoke_many,(void*)i)==0);
 for(int i=0;i<THREADS;i++) assert(pthread_join(threads[i],NULL)==0);
 atomic_store(&release_callbacks,1);
 uxm_clock_t clock={.abiVersion=1,.structSize=sizeof(clock)};
 assert(uxm_read_clock(&clock)==UXM_OK && clock.sequence%2==0);
 uxm_fft_t fft={.abiVersion=1,.structSize=sizeof(fft)};
 assert(uxm_read_fft(&fft)==UXM_OK && fft.length==0);
 uxm_buffer_t buffer={.abiVersion=1,.structSize=sizeof(buffer)};
 assert(uxm_v2_catalogue(&buffer)==UXM_BUFFER_TOO_SMALL && buffer.length>0);
 buffer.data=malloc(buffer.length);buffer.capacity=buffer.length;
 assert(uxm_v2_catalogue(&buffer)==UXM_OK);free(buffer.data);
 assert(uxm_v2_shutdown(2000)==UXM_OK);
 int n=atomic_load(&completed);for(int i=0;i<30;i++) delay();
 assert(atomic_load(&completed)==n && n==atomic_load(&accepted));
 assert(n+atomic_load(&rejected)==TOTAL && n>0 && atomic_load(&rejected)>0);
 assert(uxm_cancel(999999)==UXM_OK);
 printf("C harness: N=%d accepted=%d completed=%d rejected=%d; cancel/late-result/exactly-once/barrier OK\n",TOTAL,n,n,atomic_load(&rejected));
 return 0;
}
