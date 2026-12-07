#ifndef __GO_SEQ_FLAT_HDR__
#define __GO_SEQ_FLAT_HDR__

#include <stddef.h>
#include <stdint.h>
#include <stdlib.h>

#ifdef _WIN32
#define GOBIND_EXPORT __declspec(dllexport)
#else
#define GOBIND_EXPORT __attribute__((visibility("default")))
#endif

typedef struct nstring {
	void *ptr;
	int32_t len;
} nstring;

typedef struct nbyteslice {
	void *ptr;
	int32_t len;
} nbyteslice;

typedef int64_t nint;

typedef void (*go_seq_ref_fn)(int32_t refnum);

extern void go_seq_inc_ref(int32_t refnum);
extern void go_seq_dec_ref(int32_t refnum);

GOBIND_EXPORT void gobind_register_seq(go_seq_ref_fn inc_ref, go_seq_ref_fn dec_ref);
GOBIND_EXPORT void *gobind_malloc(size_t size);
GOBIND_EXPORT void gobind_free(void *ptr);

#endif
