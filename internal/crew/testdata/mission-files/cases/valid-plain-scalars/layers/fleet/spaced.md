---
name: spaced  
pick-me-when: Use when: asked # always
source-of-truth: "a\nb"
task-force:
  - implementer  
# a comment between items

  # an indented one
  - reviewer
builder: implementer 	
checker: reviewer  
stop-rule: True
delivery: yes  
---

    indented first line
last line
