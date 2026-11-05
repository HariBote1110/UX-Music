#define _POSIX_C_SOURCE 200809L
#include "uxcore_v2.h"
#include <assert.h>
#include <pthread.h>
#include <stdatomic.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>

enum { THREADS=4, EACH=300, TOTAL=THREADS*EACH, DIALOG_ACCEPT=TOTAL, DIALOG_CANCEL=TOTAL+1, DIALOG_HANDLE=TOTAL+2, DIALOG_FOLDER=TOTAL+3, ROOTS_SET=TOTAL+4, ROOTS_GET=TOTAL+5 };
static _Atomic int accepted, completed, rejected, release_callbacks, opened, dialog_completed, answered;
static _Atomic int seen[TOTAL+6];
static _Atomic int folder_completed, roots_completed, roots_read;
static char folder_grant[128], roots_revision[32];
static int token;
static void delay(void) { struct timespec d={0,1000000}; nanosleep(&d,NULL); }
static void completion(const uxm_completion_t *v,void *ctx) {
 assert(ctx==&token && v->requestHandle<=ROOTS_GET && v->json && v->length>0);
 assert(v->abiVersion==UXM_ABI_VERSION && v->structSize==sizeof(*v));
 assert(atomic_fetch_add(&seen[v->requestHandle],1)==0);
 char *copy=malloc(v->length+1); assert(copy); memcpy(copy,v->json,v->length); copy[v->length]=0;
 assert(strstr(copy,"\"ok\":") && strstr(copy,"\"requestId\":"));
 if(v->requestHandle==DIALOG_HANDLE) {
  assert(v->status==UXM_CANCELLED && strstr(copy,"\"code\":\"cancelled\""));
  atomic_store(&dialog_completed,1);
 } else if(v->requestHandle==DIALOG_FOLDER) {
  assert(v->status==UXM_OK && strstr(copy,"\"status\":\"selected\"") && strstr(copy,"\"kind\":\"directory\""));
  const char *id=strstr(copy,"\"grantId\":\"grant_"); assert(id);
  id+=strlen("\"grantId\":\""); size_t n=strcspn(id,"\""); assert(n<sizeof(folder_grant)); memcpy(folder_grant,id,n); folder_grant[n]=0;
  atomic_store(&folder_completed,1);
 } else if(v->requestHandle==ROOTS_GET) {
  const char *rev=strstr(copy,"\"revision\":\""); assert(rev && v->status==UXM_OK);
  rev+=strlen("\"revision\":\""); size_t n=strcspn(rev,"\""); assert(n<sizeof(roots_revision)); memcpy(roots_revision,rev,n); roots_revision[n]=0;
  atomic_store(&roots_read,1);
 } else if(v->requestHandle==ROOTS_SET) {
  assert(v->status==UXM_OK && strstr(copy,"\"available\":true"));
  atomic_store(&roots_completed,1);
 } else if(v->requestHandle==DIALOG_ACCEPT || v->requestHandle==DIALOG_CANCEL) {
  assert(v->status==UXM_OK);
  assert(strstr(copy,v->requestHandle==DIALOG_ACCEPT ? "\"status\":\"selected\"" : "\"status\":\"cancelled\""));
  if(v->requestHandle==DIALOG_ACCEPT) assert(strstr(copy,"\"grantId\":\"grant_"));
  atomic_fetch_add(&answered,1);
 } else {
  while(!atomic_load(&release_callbacks)) delay();
  atomic_fetch_add(&completed,1);
 }
 free(copy);
}
static void dialog(const uxm_dialog_t *v,void *ctx) {
 assert(ctx==&token && v->requestHandle>=DIALOG_ACCEPT && v->requestHandle<=DIALOG_FOLDER);
 if(v->action==UXM_DIALOG_OPEN) {
  char *copy=malloc(v->length+1); assert(copy); memcpy(copy,v->json,v->length); copy[v->length]=0;
  assert(strstr(copy,"\"body\":{"));
  if(v->requestHandle==DIALOG_FOLDER) assert(strstr(copy,"\"kind\":\"folder\"") && strstr(copy,"\"purpose\":\"libraryRoot\""));
  else assert(strstr(copy,"\"kind\":\"file\"") && strstr(copy,"\"purpose\":\"import\""));
  free(copy);
  if(v->requestHandle==DIALOG_HANDLE) { atomic_store(&opened,1); return; }
  const char *answer=v->requestHandle==DIALOG_ACCEPT ? "{\"status\":\"selected\",\"paths\":[\"/tmp/track.flac\"]}"
   : v->requestHandle==DIALOG_FOLDER ? "{\"status\":\"selected\",\"paths\":[\"/tmp\"]}"
   : "{\"status\":\"cancelled\"}";
  assert(uxm_v2_dialog_result(v->requestHandle,(const uint8_t *)answer,strlen(answer))==UXM_OK);
 } else assert(v->action==UXM_DIALOG_CLOSE);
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
extern void ctest_mode_off(void);
extern int ctest_hold_lock(void);
extern void ctest_release_lock(void);
extern void ctest_expected_clock(uxm_clock_t *out);
extern float ctest_expected_bin(int i);
extern int ctest_expected_bins(void);
extern double ctest_expected_rms(void);
extern char *uxm_instance_lock_holder(void);
extern void uxm_free(char *p);
int main(int argc,char **argv) {
 int mode_off=argc>1 && strcmp(argv[1],"--mode-off")==0;
 if(mode_off) ctest_mode_off();
 assert(ctest_hold_lock()==0);
 /* The published header currently has no lock-conflict status. */
 assert(uxm_v2_start_gui(NULL,0)==UXM_FAILED);
 char *legacy_holder=uxm_instance_lock_holder(); assert(legacy_holder);
 uxm_buffer_t holder={.abiVersion=1,.structSize=sizeof(holder)};
 assert(uxm_v2_instance_lock_holder(&holder)==UXM_BUFFER_TOO_SMALL);
 holder.data=malloc(holder.length+1); assert(holder.data); holder.capacity=holder.length;
 assert(uxm_v2_instance_lock_holder(&holder)==UXM_OK);holder.data[holder.length]=0;
 assert(strcmp((char *)holder.data,legacy_holder)==0);
 free(holder.data);uxm_free(legacy_holder);ctest_release_lock();
 assert(uxm_abi_version()==1);
 assert(uxm_read_clock(NULL)==UXM_INVALID);
 assert(uxm_v2_start_gui(NULL,0)==UXM_OK);
 assert(uxm_set_completion_handler(completion,&token)==UXM_OK);
 assert(uxm_v2_set_dialog_handler(dialog,&token)==UXM_OK);
 /* Each dialog needs its own requestId: selections replay by requestId, so a reused ID would return the first receipt. */
 const char *requests[]={"{\"requestId\":\"dialog-accept\",\"operationId\":\"selectLocalFiles\",\"input\":{\"body\":{\"kind\":\"file\",\"purpose\":\"import\"}}}",
  "{\"requestId\":\"dialog-cancel\",\"operationId\":\"selectLocalFiles\",\"input\":{\"body\":{\"kind\":\"file\",\"purpose\":\"import\"}}}"};
 for(uint64_t h=DIALOG_ACCEPT;h<=DIALOG_CANCEL;h++) {
  const char *request=requests[h-DIALOG_ACCEPT];
  assert(uxm_invoke((const uint8_t *)request,strlen(request),h)==UXM_OK);
  for(int i=0;i<5000&&atomic_load(&answered)<(int)(h-DIALOG_ACCEPT+1);i++) delay();
  assert(atomic_load(&answered)==(int)(h-DIALOG_ACCEPT+1));
 }
 const char open_request[]="{\"requestId\":\"dialog-open\",\"operationId\":\"selectLocalFiles\",\"input\":{\"body\":{\"kind\":\"file\",\"purpose\":\"import\"}}}";
 assert(uxm_invoke((const uint8_t *)open_request,sizeof(open_request)-1,DIALOG_HANDLE)==UXM_OK);
 for(int i=0;i<5000&&!atomic_load(&opened);i++) delay();
 assert(atomic_load(&opened)); assert(uxm_cancel(DIALOG_HANDLE)==UXM_OK);
 for(int i=0;i<5000&&!atomic_load(&dialog_completed);i++) delay();
 assert(atomic_load(&dialog_completed));
 /* Registration proof: the folder grant minted by the native answer must resolve in setLibraryRoots over the ABI. */
 const char folder_request[]="{\"requestId\":\"dialog-folder\",\"operationId\":\"selectLocalFiles\",\"input\":{\"body\":{\"kind\":\"folder\",\"purpose\":\"libraryRoot\"}}}";
 assert(uxm_invoke((const uint8_t *)folder_request,sizeof(folder_request)-1,DIALOG_FOLDER)==UXM_OK);
 for(int i=0;i<5000&&!atomic_load(&folder_completed);i++) delay();
 assert(atomic_load(&folder_completed));
 const char roots_get[]="{\"requestId\":\"roots-get\",\"operationId\":\"getLibraryRoots\",\"input\":{}}";
 assert(uxm_invoke((const uint8_t *)roots_get,sizeof(roots_get)-1,ROOTS_GET)==UXM_OK);
 for(int i=0;i<5000&&!atomic_load(&roots_read);i++) delay();
 assert(atomic_load(&roots_read));
 char roots_request[512]; int rn=snprintf(roots_request,sizeof(roots_request),"{\"requestId\":\"%s\",\"operationId\":\"setLibraryRoots\",\"input\":{\"body\":{\"expectedRevision\":\"%s\",\"grantIds\":[\"%s\"]}}}",mode_off?"roots-set-off":"roots-set",roots_revision,folder_grant);
 assert(rn>0 && (size_t)rn<sizeof(roots_request));
 assert(uxm_invoke((const uint8_t *)roots_request,(uint64_t)rn,ROOTS_SET)==UXM_OK);
 for(int i=0;i<5000&&!atomic_load(&roots_completed);i++) delay();
 assert(atomic_load(&roots_completed));
 const char late[]="{\"status\":\"selected\",\"paths\":[\"/tmp/late.flac\"]}";
 assert(uxm_v2_dialog_result(DIALOG_HANDLE,(const uint8_t *)late,sizeof(late)-1)==UXM_INVALID);
 assert(uxm_cancel(DIALOG_HANDLE)==UXM_OK);
 pthread_t threads[THREADS];
 for(size_t i=0;i<THREADS;i++) assert(pthread_create(&threads[i],NULL,invoke_many,(void*)i)==0);
 for(int i=0;i<THREADS;i++) assert(pthread_join(threads[i],NULL)==0);
 atomic_store(&release_callbacks,1);
 uxm_clock_t clock={.abiVersion=1,.structSize=sizeof(clock)}, expected={0};
 assert(uxm_read_clock(&clock)==UXM_OK && clock.sequence%2==0);
 uxm_fft_t fft={.abiVersion=1,.structSize=sizeof(fft)};
 if(mode_off) {
  assert(clock.sequence==0);
  assert(uxm_read_fft(&fft)==UXM_OK && fft.length==0);
 } else {
  ctest_expected_clock(&expected);
  assert(clock.sequence>0 && clock.generation==expected.generation);
  assert(clock.positionSeconds==expected.positionSeconds && clock.durationSeconds==expected.durationSeconds && clock.rate==expected.rate);
  assert(clock.observedAtUnixNanos>0);
  uint64_t sequence=clock.sequence;
  for(int i=0;i<5000&&clock.sequence==sequence;i++) { delay();assert(uxm_read_clock(&clock)==UXM_OK); }
  assert(clock.sequence>sequence);
  assert(uxm_read_fft(&fft)==UXM_BUFFER_TOO_SMALL && fft.length==(uint64_t)ctest_expected_bins());
  fft.capacity=fft.length;fft.values=malloc(fft.length*sizeof(float));assert(fft.values);
  assert(uxm_read_fft(&fft)==UXM_OK && fft.generation==expected.generation && fft.rms==ctest_expected_rms());
  for(uint64_t i=0;i<fft.length;i++) assert(fft.values[i]==ctest_expected_bin((int)i));
  free(fft.values);
 }
 uxm_buffer_t buffer={.abiVersion=1,.structSize=sizeof(buffer)};
 assert(uxm_v2_catalogue(&buffer)==UXM_BUFFER_TOO_SMALL && buffer.length>0);
 buffer.data=malloc(buffer.length);buffer.capacity=buffer.length;
 assert(uxm_v2_catalogue(&buffer)==UXM_OK);free(buffer.data);
 assert(uxm_v2_shutdown(2000)==UXM_OK);
 assert(uxm_read_clock(&clock)==UXM_OK && clock.rate==0);
 int n=atomic_load(&completed);for(int i=0;i<30;i++) delay();
 assert(atomic_load(&completed)==n && n==atomic_load(&accepted));
 assert(n+atomic_load(&rejected)==TOTAL && n>0 && atomic_load(&rejected)>0);
 assert(uxm_cancel(999999)==UXM_OK);
 printf("C harness: N=%d accepted=%d completed=%d rejected=%d; holder/clock/FFT/dialog-accept/dialog-cancel/cancel/late-result/exactly-once/barrier OK\n",TOTAL,n,n,atomic_load(&rejected));
 return 0;
}
