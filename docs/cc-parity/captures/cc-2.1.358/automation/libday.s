    .text
    .globl clock_gettime
    .type clock_gettime,@function
clock_gettime:
    push %rdi
    push %rsi
    mov $228,%eax
    syscall
    pop %rsi
    pop %rdi
    test %eax,%eax
    jnz 1f
    test %edi,%edi
    jnz 1f
    push %rsi
    call flagged
    pop %rsi
    test %eax,%eax
    jnz 2f
    addq $86400,(%rsi)
2:  xor %eax,%eax
1:  ret

    .globl gettimeofday
    .type gettimeofday,@function
gettimeofday:
    push %rdi
    mov $96,%eax
    syscall
    pop %rdi
    test %eax,%eax
    jnz 1f
    test %rdi,%rdi
    jz 1f
    push %rdi
    call flagged
    pop %rdi
    test %eax,%eax
    jnz 2f
    addq $86400,(%rdi)
2:  xor %eax,%eax
1:  ret

    .globl time
    .type time,@function
time:
    push %rdi
    xor %edi,%edi
    mov $201,%eax
    syscall
    push %rax
    call flagged
    test %eax,%eax
    pop %rax
    jnz 3f
    add $86400,%rax
3:  pop %rdi
    test %rdi,%rdi
    jz 4f
    mov %rax,(%rdi)
4:  ret

flagged:
    lea path(%rip),%rdi
    xor %esi,%esi
    mov $21,%eax
    syscall
    ret

    .section .rodata
path: .asciz ".zdate-next-day"
    .section .note.GNU-stack,"",@progbits
