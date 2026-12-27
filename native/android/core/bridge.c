#include <jni.h>
#include <pthread.h>
#include <stdlib.h>
#include "_cgo_export.h"

static JavaVM *vm;
static jobject service;
static pthread_mutex_t mutex = PTHREAD_MUTEX_INITIALIZER;

JNIEXPORT jint JNICALL JNI_OnLoad(JavaVM *machine, void *unused) {
    vm = machine;
    return JNI_VERSION_1_6;
}

// Dialers may run on Go threads while Android is stopping the service.
int protectSocket(int fd) {
    JNIEnv *env = NULL;
    int attached = (*vm)->GetEnv(vm, (void **)&env, JNI_VERSION_1_6) == JNI_EDETACHED;
    if (attached && (*vm)->AttachCurrentThread(vm, &env, NULL) != JNI_OK) return 0;
    if (!env) return 0;
    pthread_mutex_lock(&mutex);
    jobject vpn = service ? (*env)->NewLocalRef(env, service) : NULL;
    pthread_mutex_unlock(&mutex);
    jboolean ok = JNI_FALSE;
    if (vpn) {
        jclass cls = (*env)->GetObjectClass(env, vpn);
        jmethodID protect = (*env)->GetMethodID(env, cls, "protect", "(I)Z");
        if (protect) ok = (*env)->CallBooleanMethod(env, vpn, protect, (jint)fd);
        if ((*env)->ExceptionCheck(env)) {
            (*env)->ExceptionClear(env);
            ok = JNI_FALSE;
        }
        (*env)->DeleteLocalRef(env, cls);
        (*env)->DeleteLocalRef(env, vpn);
    }
    if (attached) (*vm)->DetachCurrentThread(vm);
    return ok;
}

JNIEXPORT jstring JNICALL Java_com_clashhalo_vpn_HaloVpnService_startNative(
    JNIEnv *env, jobject vpn, jstring home, jbyteArray config, jint fd) {
    pthread_mutex_lock(&mutex);
    if (service) (*env)->DeleteGlobalRef(env, service);
    service = (*env)->NewGlobalRef(env, vpn);
    pthread_mutex_unlock(&mutex);
    const char *path = (*env)->GetStringUTFChars(env, home, NULL);
    if (!path) return NULL;
    jbyte *bytes = (*env)->GetByteArrayElements(env, config, NULL);
    if (!bytes) {
        (*env)->ReleaseStringUTFChars(env, home, path);
        return NULL;
    }
    char *error = haloStart((char *)path, bytes, (*env)->GetArrayLength(env, config), fd);
    (*env)->ReleaseByteArrayElements(env, config, bytes, JNI_ABORT);
    (*env)->ReleaseStringUTFChars(env, home, path);
    if (!error) return NULL;
    jstring message = (*env)->NewStringUTF(env, error);
    free(error);
    return message;
}

JNIEXPORT void JNICALL Java_com_clashhalo_vpn_HaloVpnService_stopNative(JNIEnv *env, jobject vpn) {
    pthread_mutex_lock(&mutex);
    int active = service && (*env)->IsSameObject(env, vpn, service);
    if (active) {
        (*env)->DeleteGlobalRef(env, service);
        service = NULL;
    }
    pthread_mutex_unlock(&mutex);
    if (active) haloStop();
}
