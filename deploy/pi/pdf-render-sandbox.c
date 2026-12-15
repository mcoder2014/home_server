// Linux 6.2+ launcher for the unprivileged Poppler, qpdf and vips processes.
// No setuid bit or system-wide profile is needed. Fail closed on every setup error.
#define _GNU_SOURCE
#include <errno.h>
#include <fcntl.h>
#include <linux/audit.h>
#include <linux/filter.h>
#include <linux/landlock.h>
#include <linux/seccomp.h>
#include <stddef.h>
#include <stdlib.h>
#include <sys/prctl.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <unistd.h>

#if defined(__x86_64__)
#define NATIVE_ARCH AUDIT_ARCH_X86_64
#elif defined(__aarch64__)
#define NATIVE_ARCH AUDIT_ARCH_AARCH64
#else
#error Unsupported PDF renderer architecture
#endif

#define READ (LANDLOCK_ACCESS_FS_READ_FILE | LANDLOCK_ACCESS_FS_READ_DIR)
#define WRITE (LANDLOCK_ACCESS_FS_WRITE_FILE | LANDLOCK_ACCESS_FS_TRUNCATE)
#define WORK (READ | WRITE | LANDLOCK_ACCESS_FS_MAKE_REG | LANDLOCK_ACCESS_FS_REMOVE_FILE)

static void allow_path(int rules, const char *path, unsigned long long mask) {
    struct landlock_path_beneath_attr attr = {
        .allowed_access = mask,
        .parent_fd = open(path, O_PATH | O_CLOEXEC),
    };
    if (attr.parent_fd < 0 ||
        syscall(SYS_landlock_add_rule, rules, LANDLOCK_RULE_PATH_BENEATH, &attr, 0))
        _exit(125);
    close(attr.parent_fd);
}

static void restrict_files(const char *tool, const char *source) {
    struct landlock_ruleset_attr attr = {
        .handled_access_fs = (LANDLOCK_ACCESS_FS_TRUNCATE << 1) - 1,
    };
    int rules = syscall(SYS_landlock_create_ruleset, &attr, sizeof(attr), 0);
    if (rules < 0) _exit(125);
    allow_path(rules, tool, LANDLOCK_ACCESS_FS_READ_FILE | LANDLOCK_ACCESS_FS_EXECUTE);
    allow_path(rules, "/usr/lib", READ | LANDLOCK_ACCESS_FS_EXECUTE);
    allow_path(rules, "/usr/share", READ);
    allow_path(rules, "/etc/fonts", READ);
    allow_path(rules, "/var/cache/fontconfig", READ);
    allow_path(rules, "/etc/ld.so.cache", LANDLOCK_ACCESS_FS_READ_FILE);
    allow_path(rules, "/dev/null", LANDLOCK_ACCESS_FS_READ_FILE | LANDLOCK_ACCESS_FS_WRITE_FILE);
    const char *libs = getenv("LD_LIBRARY_PATH");
    if (libs) allow_path(rules, libs, READ);
    if (*source) allow_path(rules, source, LANDLOCK_ACCESS_FS_READ_FILE);
    allow_path(rules, ".", WORK);
    if (syscall(SYS_landlock_restrict_self, rules, 0)) _exit(125);
    close(rules);
}

#define DENY(n) BPF_JUMP(BPF_JMP|BPF_JEQ|BPF_K, SYS_##n, 0, 1), \
    BPF_STMT(BPF_RET|BPF_K, SECCOMP_RET_ERRNO|EPERM)
static void restrict_process(void) {
    struct sock_filter filter[] = {
        BPF_STMT(BPF_LD|BPF_W|BPF_ABS, offsetof(struct seccomp_data, arch)),
        BPF_JUMP(BPF_JMP|BPF_JEQ|BPF_K, NATIVE_ARCH, 1, 0),
        BPF_STMT(BPF_RET|BPF_K, SECCOMP_RET_KILL_PROCESS),
        BPF_STMT(BPF_LD|BPF_W|BPF_ABS, offsetof(struct seccomp_data, nr)),
        BPF_JUMP(BPF_JMP|BPF_JGE|BPF_K, 0x40000000U, 0, 1),
        BPF_STMT(BPF_RET|BPF_K, SECCOMP_RET_KILL_PROCESS),
        DENY(socket), DENY(connect), DENY(io_uring_setup), DENY(ptrace),
        DENY(process_vm_readv), DENY(process_vm_writev), DENY(pidfd_getfd),
        BPF_STMT(BPF_RET|BPF_K, SECCOMP_RET_ALLOW),
    };
    struct sock_fprog prog = {.len = sizeof(filter) / sizeof(filter[0]), .filter = filter};
    if (prctl(PR_SET_SECCOMP, SECCOMP_MODE_FILTER, &prog)) _exit(125);
}

int main(int argc, char **argv) {
    if (argc < 3 || prctl(PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0)) return 125;
    umask(0077);
    restrict_files(argv[2], argv[1]);
    restrict_process();
    execv(argv[2], argv + 2);
    return 126;
}
