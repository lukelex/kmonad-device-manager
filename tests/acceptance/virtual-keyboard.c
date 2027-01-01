// Keep a synthetic keyboard alive until the test closes stdin. Never emit input.
#include <fcntl.h>
#include <linux/uinput.h>
#include <stdio.h>
#include <stdlib.h>
#include <unistd.h>

static void check(int result) {
    if (result < 0) {
        perror("KDM test keyboard");
        exit(1);
    }
}

int main(void) {
    int fd = open("/dev/uinput", O_WRONLY | O_CLOEXEC);
    check(fd);
    check(ioctl(fd, UI_SET_EVBIT, EV_KEY));
    for (int key = KEY_1; key <= KEY_SPACE; ++key)
        check(ioctl(fd, UI_SET_KEYBIT, key));
    struct uinput_setup keyboard = {
        .id = {.bustype = BUS_VIRTUAL, .vendor = 0x1, .product = 0x2},
        .name = "KDM isolated acceptance input"
    };
    check(ioctl(fd, UI_DEV_SETUP, &keyboard));
    check(ioctl(fd, UI_DEV_CREATE));
    char sysname[128] = {0};
    check(ioctl(fd, UI_GET_SYSNAME(sizeof sysname), sysname));
    puts(sysname);
    fflush(stdout);
    (void)getchar();
    check(ioctl(fd, UI_DEV_DESTROY));
    close(fd);
    return 0;
}
